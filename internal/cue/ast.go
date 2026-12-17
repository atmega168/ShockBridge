package cue

// Mode is the output kind of a step.
type Mode byte

const (
	Shock   Mode = 'S'
	Vibrate Mode = 'V'
	Beep    Mode = 'B'
)

// Step is one sound-like event: mode, level and tracker-style effects.
type Step struct {
	Mode    Mode
	Level   int  // 0-100, percent of the device cap
	RampTo  int  // valid when HasRamp
	HasRamp bool //
	Pulses  int  // tremolo pulse count, 0 = none
	DelayMs int  // start this many ms into the step
}

// Peak is the highest level the step reaches.
func (s Step) Peak() int {
	if s.HasRamp && s.RampTo > s.Level {
		return s.RampTo
	}
	return s.Level
}

// Node is a parsed pattern expression.
type Node interface{ node() }

type (
	// StepNode plays one step.
	StepNode struct{ Step Step }
	// RestNode plays nothing for one share.
	RestNode struct{}
	// SeqNode fits weighted children into one cycle, in order.
	SeqNode struct {
		Items   []Node
		Weights []Frac
	}
	// AltNode plays one child per cycle, in turn (< >).
	AltNode struct{ Items []Node }
	// StackNode plays children at the same time (,).
	StackNode struct{ Items []Node }
	// ChoiceNode picks one child at random each cycle (|).
	ChoiceNode struct {
		Items []Node
		Seed  int
	}
	// FastNode speeds the child up by Factor (*n; /n is Factor 1/n).
	FastNode struct {
		Child  Node
		Factor Frac
	}
	// DegradeNode drops each event with probability Prob (?p).
	DegradeNode struct {
		Child Node
		Prob  float64
		Seed  int // position in the source, so each ? rolls independently
	}
	// EuclidNode plays the child in K of N equal slots, rotated left by R.
	EuclidNode struct {
		Child   Node
		K, N, R int
	}
	// PolyNode is a polymeter: Steps steps per cycle drawn from each layer.
	PolyNode struct {
		Layers [][]Node
		Steps  int
	}
)

func (StepNode) node()    {}
func (RestNode) node()    {}
func (SeqNode) node()     {}
func (AltNode) node()     {}
func (StackNode) node()   {}
func (ChoiceNode) node()  {}
func (FastNode) node()    {}
func (DegradeNode) node() {}
func (EuclidNode) node()  {}
func (PolyNode) node()    {}

// Channel is one named top-level part of a cue. Name is empty when the cue
// has no channel names.
type Channel struct {
	Name string
	Root Node
}

// Cue is a parsed cue body.
type Cue struct {
	Channels []Channel
}

// Named reports whether the cue uses channel names.
func (c *Cue) Named() bool { return len(c.Channels) > 0 && c.Channels[0].Name != "" }
