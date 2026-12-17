package cue

import (
	"fmt"
	"strconv"
)

// ParseError is a cue body error at a 1-based column.
type ParseError struct {
	Col int
	Msg string
}

func (e *ParseError) Error() string { return fmt.Sprintf("col:%d %s", e.Col, e.Msg) }

// Parse parses a cue body.
func Parse(src string) (*Cue, error) {
	p := &parser{s: src}
	c, err := p.cue()
	if err != nil {
		return nil, err
	}
	return c, nil
}

type parser struct {
	s   string
	pos int
}

func (p *parser) fail(format string, args ...any) error {
	return &ParseError{Col: p.pos + 1, Msg: fmt.Sprintf(format, args...)}
}

func (p *parser) eof() bool { return p.pos >= len(p.s) }

func (p *parser) peek() byte {
	if p.eof() {
		return 0
	}
	return p.s[p.pos]
}

func isWS(c byte) bool    { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isLower(c byte) bool { return c >= 'a' && c <= 'z' }
func isModeCh(c byte) bool {
	return c == 'S' || c == 's' || c == 'V' || c == 'v' || c == 'B' || c == 'b'
}

func (p *parser) ws() {
	for !p.eof() && isWS(p.s[p.pos]) {
		p.pos++
	}
}

// standaloneDot reports whether a '.' at pos stands alone between whitespace.
func (p *parser) standaloneDot() bool {
	if p.peek() != '.' {
		return false
	}
	before := p.pos == 0 || isWS(p.s[p.pos-1])
	after := p.pos+1 >= len(p.s) || isWS(p.s[p.pos+1])
	return before && after
}

func (p *parser) cue() (*Cue, error) {
	c := &Cue{}
	var unnamed []Node
	for {
		p.ws()
		name := p.channelName()
		root, err := p.choice()
		if err != nil {
			return nil, err
		}
		if name != "" {
			if len(unnamed) > 0 {
				return nil, p.fail("name every top-level part or none")
			}
			for _, ch := range c.Channels {
				if ch.Name == name {
					return nil, p.fail("channel %q used twice", name)
				}
			}
			c.Channels = append(c.Channels, Channel{Name: name, Root: root})
		} else {
			if len(c.Channels) > 0 {
				return nil, p.fail("name every top-level part or none")
			}
			unnamed = append(unnamed, root)
		}
		p.ws()
		if p.eof() {
			break
		}
		if p.peek() != ',' {
			return nil, p.fail("unexpected %q", p.peek())
		}
		p.pos++
	}
	if len(unnamed) == 1 {
		c.Channels = []Channel{{Root: unnamed[0]}}
	} else if len(unnamed) > 1 {
		c.Channels = []Channel{{Root: StackNode{Items: unnamed}}}
	}
	return c, nil
}

// channelName consumes "name:" if present.
func (p *parser) channelName() string {
	i := p.pos
	if i >= len(p.s) || !isLower(p.s[i]) {
		return ""
	}
	for i < len(p.s) && (isLower(p.s[i]) || isDigit(p.s[i])) {
		i++
	}
	if i < len(p.s) && p.s[i] == ':' {
		name := p.s[p.pos:i]
		p.pos = i + 1
		return name
	}
	return ""
}

func (p *parser) stack() (Node, error) {
	var items []Node
	for {
		n, err := p.choice()
		if err != nil {
			return nil, err
		}
		items = append(items, n)
		p.ws()
		if p.peek() != ',' {
			break
		}
		p.pos++
	}
	if len(items) == 1 {
		return items[0], nil
	}
	return StackNode{Items: items}, nil
}

func (p *parser) choice() (Node, error) {
	seed := p.pos
	var items []Node
	for {
		n, err := p.sequence()
		if err != nil {
			return nil, err
		}
		items = append(items, n)
		p.ws()
		if p.peek() != '|' {
			break
		}
		p.pos++
	}
	if len(items) == 1 {
		return items[0], nil
	}
	return ChoiceNode{Items: items, Seed: seed}, nil
}

func (p *parser) sequence() (Node, error) {
	var groups []Node
	for {
		g, err := p.group()
		if err != nil {
			return nil, err
		}
		groups = append(groups, g)
		p.ws()
		if !p.standaloneDot() {
			break
		}
		p.pos++
	}
	if len(groups) == 1 {
		return groups[0], nil
	}
	w := make([]Frac, len(groups))
	for i := range w {
		w[i] = I(1)
	}
	return SeqNode{Items: groups, Weights: w}, nil
}

func (p *parser) group() (Node, error) {
	seq := SeqNode{}
	for {
		p.ws()
		c := p.peek()
		if p.eof() || c == ',' || c == '|' || c == ']' || c == '>' || c == '}' || p.standaloneDot() {
			break
		}
		switch {
		case c == '_':
			if len(seq.Items) == 0 {
				return nil, p.fail("'_' needs a step before it")
			}
			p.pos++
			seq.Weights[len(seq.Weights)-1] = seq.Weights[len(seq.Weights)-1].Add(I(1))
			continue
		case c == '!' && (p.pos+1 >= len(p.s) || isWS(p.s[p.pos+1])):
			if len(seq.Items) == 0 {
				return nil, p.fail("'!' needs a step before it")
			}
			p.pos++
			seq.Items = append(seq.Items, seq.Items[len(seq.Items)-1])
			seq.Weights = append(seq.Weights, seq.Weights[len(seq.Weights)-1])
			continue
		}
		n, weight, count, err := p.term()
		if err != nil {
			return nil, err
		}
		for range count {
			seq.Items = append(seq.Items, n)
			seq.Weights = append(seq.Weights, weight)
		}
	}
	if len(seq.Items) == 0 {
		return nil, p.fail("expected a step")
	}
	if len(seq.Items) == 1 && seq.Weights[0] == I(1) {
		return seq.Items[0], nil
	}
	return seq, nil
}

// term parses an atom and its modifiers. It returns the node, its weight in
// the enclosing sequence and how many times it repeats as new steps.
func (p *parser) term() (Node, Frac, int, error) {
	n, err := p.atom()
	if err != nil {
		return nil, Frac{}, 0, err
	}
	weight, count := I(1), 1
	for !p.eof() {
		col := p.pos
		switch p.peek() {
		case '*', '/':
			op := p.peek()
			p.pos++
			f, err := p.positive()
			if err != nil {
				return nil, Frac{}, 0, err
			}
			if op == '/' {
				f = I(1).Div(f)
			}
			n = FastNode{Child: n, Factor: f}
		case '!':
			p.pos++
			if isDigit(p.peek()) {
				k, err := p.integer(1, 64)
				if err != nil {
					return nil, Frac{}, 0, err
				}
				count = k
			} else {
				count = 2
			}
		case '@':
			p.pos++
			f, err := p.positive()
			if err != nil {
				return nil, Frac{}, 0, err
			}
			weight = f
		case '?':
			p.pos++
			prob := 0.5
			if isDigit(p.peek()) || p.peek() == '.' {
				f, err := p.float()
				if err != nil {
					return nil, Frac{}, 0, err
				}
				if f < 0 || f > 1 {
					p.pos = col + 1
					return nil, Frac{}, 0, p.fail("probability must be 0 to 1")
				}
				prob = f
			}
			n = DegradeNode{Child: n, Prob: prob, Seed: col}
		case '(':
			p.pos++
			e := EuclidNode{Child: n}
			if e.K, err = p.integer(0, 256); err != nil {
				return nil, Frac{}, 0, err
			}
			if err = p.expect(','); err != nil {
				return nil, Frac{}, 0, err
			}
			if e.N, err = p.integer(1, 256); err != nil {
				return nil, Frac{}, 0, err
			}
			if p.peek() == ',' {
				p.pos++
				if e.R, err = p.integer(0, 256); err != nil {
					return nil, Frac{}, 0, err
				}
			}
			if err = p.expect(')'); err != nil {
				return nil, Frac{}, 0, err
			}
			if e.K > e.N {
				p.pos = col + 1
				return nil, Frac{}, 0, p.fail("more hits than slots")
			}
			n = e
		default:
			return n, weight, count, nil
		}
	}
	return n, weight, count, nil
}

func (p *parser) expect(c byte) error {
	if p.peek() != c {
		return p.fail("expected '%c'", c)
	}
	p.pos++
	return nil
}

func (p *parser) atom() (Node, error) {
	switch c := p.peek(); {
	case c == '~' || c == '-':
		p.pos++
		return RestNode{}, nil
	case c == '[':
		p.pos++
		n, err := p.stack()
		if err != nil {
			return nil, err
		}
		p.ws()
		return n, p.expect(']')
	case c == '<':
		p.pos++
		n, err := p.stack()
		if err != nil {
			return nil, err
		}
		p.ws()
		if err := p.expect('>'); err != nil {
			return nil, err
		}
		// < a b c > alternates the steps of its sequence; a stack inside
		// alternates each layer independently.
		return alternate(n), nil
	case c == '{':
		return p.poly()
	case isModeCh(c):
		return p.step()
	case c == 0:
		return nil, p.fail("unexpected end")
	default:
		return nil, p.fail("unexpected %q", c)
	}
}

func alternate(n Node) Node {
	switch v := n.(type) {
	case SeqNode:
		// Weights do not apply across cycles; each item takes one cycle.
		return AltNode{Items: v.Items}
	case StackNode:
		items := make([]Node, len(v.Items))
		for i, it := range v.Items {
			items[i] = alternate(it)
		}
		return StackNode{Items: items}
	default:
		return n
	}
}

func (p *parser) poly() (Node, error) {
	p.pos++ // {
	var layers [][]Node
	for {
		n, err := p.choice()
		if err != nil {
			return nil, err
		}
		if s, ok := n.(SeqNode); ok {
			layers = append(layers, s.Items)
		} else {
			layers = append(layers, []Node{n})
		}
		p.ws()
		if p.peek() != ',' {
			break
		}
		p.pos++
	}
	if err := p.expect('}'); err != nil {
		return nil, err
	}
	steps := len(layers[0])
	if p.peek() == '%' {
		p.pos++
		k, err := p.integer(1, 256)
		if err != nil {
			return nil, err
		}
		steps = k
	}
	return PolyNode{Layers: layers, Steps: steps}, nil
}

func (p *parser) step() (Node, error) {
	start := p.pos
	st := Step{Mode: Mode(p.s[p.pos] &^ 0x20)}
	p.pos++
	if isDigit(p.peek()) {
		v, err := p.integer(0, 100)
		if err != nil {
			return nil, err
		}
		st.Level = v
	} else if st.Mode == Beep {
		st.Level = 100
	} else {
		return nil, p.fail("%c needs a level 0 to 100", st.Mode)
	}
	seen := map[byte]bool{}
	for !p.eof() {
		c := p.peek()
		if (c != '>' && c != 't' && c != '+') || p.pos+1 >= len(p.s) || !isDigit(p.s[p.pos+1]) {
			break
		}
		if seen[c] {
			return nil, p.fail("effect '%c' used twice", c)
		}
		seen[c] = true
		p.pos++
		var err error
		switch c {
		case '>':
			st.HasRamp = true
			st.RampTo, err = p.integer(0, 100)
		case 't':
			st.Pulses, err = p.integer(1, 64)
		case '+':
			st.DelayMs, err = p.integer(0, 600000)
		}
		if err != nil {
			return nil, err
		}
	}
	if c := p.peek(); !p.eof() && (isModeCh(c) || isDigit(c) || isLower(c) || c == 't') {
		p.pos = start
		return nil, p.fail("bad step")
	}
	return StepNode{Step: st}, nil
}

func (p *parser) integer(lo, hi int) (int, error) {
	start := p.pos
	for isDigit(p.peek()) {
		p.pos++
	}
	if start == p.pos {
		return 0, p.fail("expected a number")
	}
	v, err := strconv.Atoi(p.s[start:p.pos])
	if err != nil || v < lo || v > hi {
		p.pos = start
		return 0, p.fail("number must be %d to %d", lo, hi)
	}
	return v, nil
}

func (p *parser) float() (float64, error) {
	start := p.pos
	for isDigit(p.peek()) || p.peek() == '.' {
		p.pos++
	}
	v, err := strconv.ParseFloat(p.s[start:p.pos], 64)
	if err != nil {
		p.pos = start
		return 0, p.fail("expected a number")
	}
	return v, nil
}

func (p *parser) positive() (Frac, error) {
	start := p.pos
	f, err := p.float()
	if err != nil {
		return Frac{}, err
	}
	if f <= 0 || f > 1024 {
		p.pos = start
		return Frac{}, p.fail("number must be above 0 and at most 1024")
	}
	return FracFromFloat(f), nil
}
