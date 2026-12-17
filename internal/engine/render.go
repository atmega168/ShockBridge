// Package engine turns compiled cues into per-device output and plays it.
package engine

import (
	"math"

	"github.com/atmega168/ShockBridge/internal/cue"
)

// Handling is how a slot's max level applies.
type Handling int

const (
	Clamp Handling = 0 // levels above max become max
	Scale Handling = 1 // all levels scale so the cue's peak becomes max
)

// Levels is the value pipeline for one play on one device.
type Levels struct {
	SlotMax   int      // 0-100
	Handling  Handling //
	CuePeak   int      // highest level in the cue, for Scale
	Intensity float64  // play intensity %, 0-100
	Global    float64  // global intensity %, 0-100
}

// Percent runs a step level through slot max, play intensity and global
// intensity. The result is a percent of the device cap for that mode.
func (lv Levels) Percent(level int) (p float64, clamped bool) {
	l := float64(level)
	max := float64(lv.SlotMax)
	switch lv.Handling {
	case Scale:
		if lv.CuePeak > lv.SlotMax && lv.CuePeak > 0 {
			l = l * max / float64(lv.CuePeak)
		}
	default:
		if l > max {
			l, clamped = max, true
		}
	}
	return l * lv.Intensity / 100 * lv.Global / 100, clamped
}

// Caps is a device's per-mode cap on the service's 0-100 scale. Beep has no cap.
type Caps struct {
	Shock, Vibrate int
}

func (c Caps) of(m cue.Mode) int {
	switch m {
	case cue.Shock:
		return c.Shock
	case cue.Vibrate:
		return c.Vibrate
	}
	return 100
}

// Segment is one piece of device output on the 50 ms grid.
type Segment struct {
	Mode    cue.Mode
	StartMs int
	EndMs   int
	Percent float64 // after the value pipeline, percent of the cap
	Value   int     // device value on the service's 0-100 scale
}

// Dose is the segment's contribution to the shock dose budget in %-seconds.
func (s Segment) Dose() float64 {
	if s.Mode != cue.Shock {
		return 0
	}
	return s.Percent * float64(s.EndMs-s.StartMs) / 1000
}

// Note records a dropped or clamped event, reported at verbose levels.
type Note struct {
	Kind    string // "drop" or "clamp"
	Channel string
	AtMs    int
	LenMs   int
	Level   int
	To      int
	Reason  string
}

// Render merges a device's events into segments: drops events shorter than
// minIntervalMs, renders ramps as a staircase, merges layers per 50 ms slot
// (shock over vibrate over beep, highest level within a mode) and applies the
// value pipeline and caps.
func Render(events []cue.Event, minIntervalMs int, lv Levels, caps Caps) ([]Segment, []Note) {
	if minIntervalMs < cue.GridMs {
		minIntervalMs = cue.GridMs
	}
	type piece struct {
		mode       cue.Mode
		start, end int
		level      int
		channel    string
	}
	var pieces []piece
	var notes []Note
	for _, e := range events {
		n := e.EndMs - e.StartMs
		if n < minIntervalMs {
			notes = append(notes, Note{Kind: "drop", Channel: e.Channel, AtMs: e.StartMs, LenMs: n, Reason: "min_interval"})
			continue
		}
		if e.From == e.To {
			pieces = append(pieces, piece{e.Mode, e.StartMs, e.EndMs, e.From, e.Channel})
			continue
		}
		// Staircase: segments one min interval long, each at the ramp's
		// value at its midpoint; a short leftover joins the last segment.
		steps := n / minIntervalMs
		for i := range steps {
			a := e.StartMs + i*minIntervalMs
			b := a + minIntervalMs
			if i == steps-1 {
				b = e.EndMs
			}
			mid := float64(a+b)/2 - float64(e.StartMs)
			lvl := float64(e.From) + (float64(e.To-e.From))*mid/float64(n)
			pieces = append(pieces, piece{e.Mode, a, b, int(math.Round(lvl)), e.Channel})
		}
	}

	type cell struct {
		mode  cue.Mode
		level int
		start bool // a piece begins here
		set   bool
		ch    string
	}
	end := 0
	for _, p := range pieces {
		end = max(end, p.end)
	}
	cells := make([]cell, end/cue.GridMs)
	rank := map[cue.Mode]int{cue.Shock: 3, cue.Vibrate: 2, cue.Beep: 1}
	for _, p := range pieces {
		for i := p.start / cue.GridMs; i < p.end/cue.GridMs; i++ {
			c := &cells[i]
			if !c.set || rank[p.mode] > rank[c.mode] || (p.mode == c.mode && p.level > c.level) {
				c.mode, c.level, c.set, c.ch = p.mode, p.level, true, p.channel
			}
			if i == p.start/cue.GridMs {
				c.start = true
			}
		}
	}

	var segs []Segment
	clampedAt := map[int]bool{}
	for i := 0; i < len(cells); {
		c := cells[i]
		if !c.set || c.level == 0 {
			i++
			continue
		}
		j := i + 1
		for j < len(cells) && cells[j].set && !cells[j].start && cells[j].mode == c.mode && cells[j].level == c.level {
			j++
		}
		pct, clamped := lv.Percent(c.level)
		if clamped && !clampedAt[i] {
			clampedAt[i] = true
			notes = append(notes, Note{Kind: "clamp", Channel: c.ch, AtMs: i * cue.GridMs, Level: c.level, To: lv.SlotMax, Reason: "slot_max"})
		}
		val := int(math.Round(float64(caps.of(c.mode)) * pct / 100))
		if val > 0 {
			segs = append(segs, Segment{Mode: c.mode, StartMs: i * cue.GridMs, EndMs: j * cue.GridMs, Percent: pct, Value: val})
		}
		i = j
	}
	return segs, notes
}

// TotalDose sums the shock dose of segments in %-seconds.
func TotalDose(segs []Segment) float64 {
	d := 0.0
	for _, s := range segs {
		d += s.Dose()
	}
	return d
}
