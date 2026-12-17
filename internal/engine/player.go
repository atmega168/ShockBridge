package engine

import (
	"context"
	"sync"
	"time"

	"github.com/atmega168/ShockBridge/internal/cue"
	"github.com/atmega168/ShockBridge/internal/device"
)

// plan is one play on one device.
type plan struct {
	slot     int
	cueName  string
	priority int
	segs     []Segment
	endMs    int
}

// player runs plans on one device against absolute deadlines.
type player struct {
	dev *Device
	eng *Engine

	mu      sync.Mutex
	current *plan
	queue   []*plan
	paused  bool
	wake    chan struct{}
	cancel  context.CancelFunc
}

func newPlayer(e *Engine, d *Device) *player {
	p := &player{dev: d, eng: e, wake: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	go p.loop(ctx)
	return p
}

func (p *player) poke() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// busy reports the running plan's priority, or -1 when idle.
func (p *player) busy() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current == nil {
		return -1
	}
	return p.current.priority
}

func (p *player) replace(pl *plan) {
	p.mu.Lock()
	p.queue = []*plan{pl}
	interrupted := p.current != nil
	p.current = nil
	p.paused = false
	p.mu.Unlock()
	if interrupted {
		p.dev.stopOutput()
	}
	p.poke()
}

func (p *player) enqueue(pl *plan) {
	p.mu.Lock()
	p.queue = append(p.queue, pl)
	p.mu.Unlock()
	p.poke()
}

// stop ends the current plan and flushes the queue. It reports whether
// anything was playing.
func (p *player) stop() bool {
	p.mu.Lock()
	was := p.current != nil || len(p.queue) > 0
	p.current, p.queue, p.paused = nil, nil, false
	p.mu.Unlock()
	p.dev.stopOutput()
	p.poke()
	return was
}

// stopSlot stops plans of one slot only.
func (p *player) stopSlot(slot int) bool {
	p.mu.Lock()
	hit := false
	q := p.queue[:0]
	for _, pl := range p.queue {
		if pl.slot == slot {
			hit = true
			continue
		}
		q = append(q, pl)
	}
	p.queue = q
	cur := p.current != nil && p.current.slot == slot
	if cur {
		p.current = nil
		hit = true
	}
	p.mu.Unlock()
	if cur {
		p.dev.stopOutput()
		p.poke()
	}
	return hit
}

// setPaused pauses or resumes the current plan; slot 0 matches any slot.
func (p *player) setPaused(v bool, slot int) bool {
	p.mu.Lock()
	changed := p.current != nil && p.paused != v && (slot == 0 || p.current.slot == slot)
	if changed {
		p.paused = v
	}
	p.mu.Unlock()
	if changed {
		if v {
			p.dev.stopOutput()
		}
		p.poke()
	}
	return changed
}

func (p *player) close() { p.cancel() }

func (p *player) loop(ctx context.Context) {
	for {
		p.mu.Lock()
		if p.current == nil && len(p.queue) > 0 {
			p.current, p.queue = p.queue[0], p.queue[1:]
		}
		pl := p.current
		p.mu.Unlock()
		if pl == nil {
			select {
			case <-ctx.Done():
				return
			case <-p.wake:
				continue
			}
		}
		p.run(ctx, pl)
		p.mu.Lock()
		if p.current == pl {
			p.current = nil
		}
		p.mu.Unlock()
	}
}

// run plays one plan; it returns early when the plan is replaced or stopped.
func (p *player) run(ctx context.Context, pl *plan) {
	still := func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.current == pl
	}
	p.eng.emit(evLine("start", pl, p.dev.Num, ""))
	start := time.Now()
	var pausedFor time.Duration
	doseOut := false
	wait := func(at time.Time) bool {
		for {
			p.mu.Lock()
			paused := p.paused
			p.mu.Unlock()
			if !still() {
				return false
			}
			if paused {
				pauseStart := time.Now()
				p.eng.emit(evLine("pause", pl, p.dev.Num, ""))
				for {
					select {
					case <-ctx.Done():
						return false
					case <-p.wake:
					}
					p.mu.Lock()
					paused = p.paused
					p.mu.Unlock()
					if !still() {
						return false
					}
					if !paused {
						break
					}
				}
				pausedFor += time.Since(pauseStart)
				at = at.Add(time.Since(pauseStart))
				p.eng.emit(evLine("resume", pl, p.dev.Num, ""))
				continue
			}
			d := time.Until(at)
			if d <= 0 {
				return true
			}
			t := time.NewTimer(d)
			select {
			case <-ctx.Done():
				t.Stop()
				return false
			case <-p.wake:
				t.Stop()
			case <-t.C:
				return true
			}
		}
	}
	for _, s := range pl.segs {
		if !wait(start.Add(pausedFor + time.Duration(s.StartMs)*time.Millisecond)) {
			if !still() {
				p.eng.emit(evLine("stop", pl, p.dev.Num, ""))
			}
			return
		}
		dur := time.Duration(s.EndMs-s.StartMs) * time.Millisecond
		if s.Mode == cue.Shock {
			if doseOut {
				continue
			}
			want := s.Dose()
			got := p.dev.bucket.Take(time.Now(), want)
			if got < want {
				doseOut = true
				p.eng.emit(evLine("dose", pl, p.dev.Num, fmtKV("at", s.StartMs, "used", p.dev.bucket.Used(time.Now()), "budget", p.dev.bucket.Budget)))
				if got <= 0 {
					continue
				}
				// Shorten the segment to the dose that fit.
				dur = time.Duration(float64(dur) * got / want).Round(cue.GridMs * time.Millisecond)
				if dur <= 0 {
					continue
				}
			}
		}
		if err := p.dev.send(ctx, opOf(s.Mode), s.Value, dur); err != nil {
			p.eng.emit(evLine("error", pl, p.dev.Num, "msg:"+quoteKV(err.Error())))
		}
	}
	if wait(start.Add(pausedFor + time.Duration(pl.endMs)*time.Millisecond)) {
		p.eng.emit(evLine("end", pl, p.dev.Num, ""))
	}
}

func opOf(m cue.Mode) device.Op {
	switch m {
	case cue.Shock:
		return device.Shock
	case cue.Vibrate:
		return device.Vibrate
	}
	return device.Beep
}
