package cue

import (
	"errors"
	"math"
)

// GridMs is the time quantum of all output.
const GridMs = 50

// MaxPeriod caps how many cycles a cue may take to repeat.
const MaxPeriod = 1024

// ErrPeriod is returned for cues whose period exceeds MaxPeriod.
var ErrPeriod = errors.New("cue takes too many cycles to repeat")

// Event is one timed output of a cue, before any device settings apply.
// Times are milliseconds from the start of play, rounded to the 50 ms grid.
type Event struct {
	Channel  string
	Mode     Mode
	StartMs  int
	EndMs    int
	From, To int // level at start and end (equal unless the step ramps)
}

// Options control compilation.
type Options struct {
	CycleMs float64 // cycle length after rate scaling; default 1000
	Loops   int     // number of periods to render; must be at least 1
	Worst   bool    // every ? fires, every | takes its highest-dose option
	Seed    int64   // random seed for ? and |
}

// Period returns the number of cycles the cue takes to repeat.
func (c *Cue) Period() (int64, error) {
	p := int64(1)
	for _, ch := range c.Channels {
		p = lcm(p, period(ch.Root))
		if p > MaxPeriod || p <= 0 {
			return 0, ErrPeriod
		}
	}
	return p, nil
}

// Peak is the highest level any step in the cue reaches.
func (c *Cue) Peak() int {
	peak := 0
	var walk func(Node)
	walk = func(n Node) {
		switch v := n.(type) {
		case StepNode:
			peak = max(peak, v.Step.Peak())
		case SeqNode:
			for _, it := range v.Items {
				walk(it)
			}
		case AltNode:
			for _, it := range v.Items {
				walk(it)
			}
		case StackNode:
			for _, it := range v.Items {
				walk(it)
			}
		case ChoiceNode:
			for _, it := range v.Items {
				walk(it)
			}
		case FastNode:
			walk(v.Child)
		case DegradeNode:
			walk(v.Child)
		case EuclidNode:
			walk(v.Child)
		case PolyNode:
			for _, l := range v.Layers {
				for _, it := range l {
					walk(it)
				}
			}
		}
	}
	for _, ch := range c.Channels {
		walk(ch.Root)
	}
	return peak
}

// Compile renders Loops periods of the cue into grid-aligned events, sorted
// by start time within each channel.
func (c *Cue) Compile(o Options) ([]Event, error) {
	if o.CycleMs <= 0 {
		o.CycleMs = 1000
	}
	if o.Loops < 1 {
		o.Loops = 1
	}
	per, err := c.Period()
	if err != nil {
		return nil, err
	}
	span := Span{I(0), I(per * int64(o.Loops))}
	cx := &ctx{worst: o.Worst, seed: o.Seed}
	var out []Event
	for _, ch := range c.Channels {
		hs := build(ch.Root)(cx, span)
		sortHaps(hs)
		for _, h := range hs {
			// Only onsets inside the query; a fragment that started earlier
			// was rendered with its own onset.
			if h.part.Begin != h.whole.Begin {
				continue
			}
			out = append(out, expand(ch.Name, h, o.CycleMs)...)
		}
	}
	return out, nil
}

// expand turns one step into events: delay, tremolo pulses, ramp endpoints.
func expand(channel string, h hap, cycleMs float64) []Event {
	st := h.step
	start := h.whole.Begin.Float() * cycleMs
	end := h.whole.End.Float() * cycleMs
	full := end - start
	start += float64(st.DelayMs)
	if start >= end {
		return nil
	}
	levelAt := func(t float64) int {
		if !st.HasRamp || full <= 0 {
			return st.Level
		}
		frac := (t - (end - full)) / full
		return int(math.Round(float64(st.Level) + frac*float64(st.RampTo-st.Level)))
	}
	if st.Level == 0 && (!st.HasRamp || st.RampTo == 0) {
		return nil
	}
	mk := func(a, b float64) Event {
		return Event{Channel: channel, Mode: st.Mode, StartMs: grid(a), EndMs: grid(b), From: levelAt(a), To: levelAt(b)}
	}
	if st.Pulses == 0 {
		return []Event{mk(start, end)}
	}
	var out []Event
	piece := (end - start) / float64(2*st.Pulses)
	for i := range st.Pulses {
		a := start + float64(2*i)*piece
		out = append(out, mk(a, a+piece))
	}
	return out
}

// grid rounds ms to the nearest multiple of GridMs, ties up.
func grid(ms float64) int {
	return int(math.Floor(ms/GridMs+0.5+1e-9)) * GridMs
}
