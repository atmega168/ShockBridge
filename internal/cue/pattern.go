package cue

import (
	"hash/fnv"
	"sort"
)

// hap is one step occurrence. whole is the step's full time span; part is the
// piece of it inside the query.
type hap struct {
	whole, part Span
	step        Step
}

// ctx controls random choices while querying.
type ctx struct {
	worst bool  // every ? fires and every | picks its highest-dose option
	seed  int64 // varies the random rolls between plays
}

// rnd returns a deterministic number in [0, 1) for a seed, site and time.
func (c *ctx) rnd(site int, t Frac) float64 {
	h := fnv.New64a()
	var buf [32]byte
	put := func(off int, v int64) {
		for i := range 8 {
			buf[off+i] = byte(v >> (8 * i))
		}
	}
	put(0, c.seed)
	put(8, int64(site))
	put(16, t.n)
	put(24, t.d)
	h.Write(buf[:])
	return float64(h.Sum64()>>11) / float64(1<<53)
}

type pattern func(c *ctx, q Span) []hap

func silence(*ctx, Span) []hap { return nil }

func pure(st Step) pattern {
	return func(_ *ctx, q Span) []hap {
		var out []hap
		for _, piece := range q.cycles() {
			b := I(piece.Begin.Floor())
			out = append(out, hap{whole: Span{b, b.Add(I(1))}, part: piece, step: st})
		}
		return out
	}
}

// fast speeds p up by f.
func fast(f Frac, p pattern) pattern {
	if f.IsZero() {
		return silence
	}
	return func(c *ctx, q Span) []hap {
		hs := p(c, Span{q.Begin.Mul(f), q.End.Mul(f)})
		for i := range hs {
			hs[i].whole = Span{hs[i].whole.Begin.Div(f), hs[i].whole.End.Div(f)}
			hs[i].part = Span{hs[i].part.Begin.Div(f), hs[i].part.End.Div(f)}
		}
		return hs
	}
}

// compress squeezes each cycle of p into [b, e) of the same cycle.
func compress(b, e Frac, p pattern) pattern {
	width := e.Sub(b)
	return func(c *ctx, q Span) []hap {
		var out []hap
		for _, piece := range q.cycles() {
			cyc := I(piece.Begin.Floor())
			window := Span{cyc.Add(b), cyc.Add(e)}
			in, ok := piece.intersect(window)
			if !ok {
				continue
			}
			toInner := func(t Frac) Frac { return cyc.Add(t.Sub(window.Begin).Div(width)) }
			toOuter := func(t Frac) Frac { return window.Begin.Add(t.Sub(cyc).Mul(width)) }
			for _, h := range p(c, Span{toInner(in.Begin), toInner(in.End)}) {
				h.whole = Span{toOuter(h.whole.Begin), toOuter(h.whole.End)}
				h.part = Span{toOuter(h.part.Begin), toOuter(h.part.End)}
				out = append(out, h)
			}
		}
		return out
	}
}

// timecat fits weighted patterns into each cycle, in order.
func timecat(items []pattern, weights []Frac) pattern {
	total := I(0)
	for _, w := range weights {
		total = total.Add(w)
	}
	var parts []pattern
	off := I(0)
	for i, it := range items {
		b := off.Div(total)
		off = off.Add(weights[i])
		parts = append(parts, compress(b, off.Div(total), it))
	}
	return stack(parts)
}

func stack(items []pattern) pattern {
	return func(c *ctx, q Span) []hap {
		var out []hap
		for _, it := range items {
			out = append(out, it(c, q)...)
		}
		return out
	}
}

// slowcat plays one item per cycle, in turn. Each item keeps its own cycle count.
func slowcat(items []pattern) pattern {
	n := int64(len(items))
	return func(c *ctx, q Span) []hap {
		var out []hap
		for _, piece := range q.cycles() {
			cyc := piece.Begin.Floor()
			i := ((cyc % n) + n) % n
			inner := cyc / n
			if cyc < 0 && cyc%n != 0 {
				inner--
			}
			offset := I(cyc - inner)
			for _, h := range items[i](c, Span{piece.Begin.Sub(offset), piece.End.Sub(offset)}) {
				h.whole = Span{h.whole.Begin.Add(offset), h.whole.End.Add(offset)}
				h.part = Span{h.part.Begin.Add(offset), h.part.End.Add(offset)}
				out = append(out, h)
			}
		}
		return out
	}
}

// choose picks one item per cycle at random, or the highest-dose one in worst mode.
func choose(site int, items []pattern) pattern {
	return func(c *ctx, q Span) []hap {
		var out []hap
		for _, piece := range q.cycles() {
			cyc := I(piece.Begin.Floor())
			if c.worst {
				full := Span{cyc, cyc.Add(I(1))}
				best, bestDose := 0, -1.0
				for i, it := range items {
					if d := shockDose(it(c, full)); d > bestDose {
						best, bestDose = i, d
					}
				}
				out = append(out, items[best](c, piece)...)
				continue
			}
			i := int(c.rnd(site, cyc) * float64(len(items)))
			out = append(out, items[i](c, piece)...)
		}
		return out
	}
}

// shockDose sums level x cycles over shock onsets, for worst-case choices.
func shockDose(hs []hap) float64 {
	d := 0.0
	for _, h := range hs {
		if h.step.Mode == Shock {
			d += float64(h.step.Peak()) * h.part.End.Sub(h.part.Begin).Float()
		}
	}
	return d
}

func degrade(site int, prob float64, p pattern) pattern {
	return func(c *ctx, q Span) []hap {
		hs := p(c, q)
		if c.worst || prob == 0 {
			return hs
		}
		out := hs[:0]
		for _, h := range hs {
			if c.rnd(site, h.whole.Begin) >= prob {
				out = append(out, h)
			}
		}
		return out
	}
}

// bjorklund spreads k hits over n slots as evenly as possible.
func bjorklund(k, n int) []bool {
	out := make([]bool, n)
	if k == 0 {
		return out
	}
	// Bresenham form gives the same rotation class as Bjorklund; rotate so the
	// pattern starts on a hit, as Strudel and Toussaint's tables do.
	for i := range n {
		out[i] = (i*k)%n < k
	}
	return out
}

func euclid(k, n, r int, p pattern) pattern {
	hits := bjorklund(k, n)
	items := make([]pattern, n)
	weights := make([]Frac, n)
	for i := range n {
		weights[i] = I(1)
		if hits[(i+r)%n] {
			items[i] = p
		} else {
			items[i] = silence
		}
	}
	return timecat(items, weights)
}

// build turns a node into a pattern.
func build(n Node) pattern {
	switch v := n.(type) {
	case StepNode:
		return pure(v.Step)
	case RestNode:
		return silence
	case SeqNode:
		items := make([]pattern, len(v.Items))
		for i, it := range v.Items {
			items[i] = build(it)
		}
		return timecat(items, v.Weights)
	case AltNode:
		items := make([]pattern, len(v.Items))
		for i, it := range v.Items {
			items[i] = build(it)
		}
		return slowcat(items)
	case StackNode:
		items := make([]pattern, len(v.Items))
		for i, it := range v.Items {
			items[i] = build(it)
		}
		return stack(items)
	case ChoiceNode:
		items := make([]pattern, len(v.Items))
		for i, it := range v.Items {
			items[i] = build(it)
		}
		return choose(v.Seed, items)
	case FastNode:
		return fast(v.Factor, build(v.Child))
	case DegradeNode:
		return degrade(v.Seed, v.Prob, build(v.Child))
	case EuclidNode:
		return euclid(v.K, v.N, v.R, build(v.Child))
	case PolyNode:
		var layers []pattern
		for _, l := range v.Layers {
			items := make([]pattern, len(l))
			weights := make([]Frac, len(l))
			for i, it := range l {
				items[i] = build(it)
				weights[i] = I(1)
			}
			layers = append(layers, fast(F(int64(v.Steps), int64(len(l))), timecat(items, weights)))
		}
		return stack(layers)
	}
	return silence
}

// period returns how many cycles n takes to repeat exactly (ignoring randomness).
func period(n Node) int64 {
	switch v := n.(type) {
	case SeqNode:
		p := int64(1)
		for _, it := range v.Items {
			p = lcm(p, period(it))
		}
		return p
	case AltNode:
		p := int64(1)
		for _, it := range v.Items {
			p = lcm(p, period(it))
		}
		return p * int64(len(v.Items))
	case StackNode:
		p := int64(1)
		for _, it := range v.Items {
			p = lcm(p, period(it))
		}
		return p
	case ChoiceNode:
		p := int64(1)
		for _, it := range v.Items {
			p = lcm(p, period(it))
		}
		return p
	case FastNode:
		return scaledPeriod(period(v.Child), v.Factor)
	case DegradeNode:
		return period(v.Child)
	case EuclidNode:
		return period(v.Child)
	case PolyNode:
		p := int64(1)
		for _, l := range v.Layers {
			lp := int64(1)
			for _, it := range l {
				lp = lcm(lp, period(it))
			}
			p = lcm(p, scaledPeriod(lp, F(int64(v.Steps), int64(len(l)))))
		}
		return p
	}
	return 1
}

// scaledPeriod is the period of a pattern with period p sped up by f: the
// smallest whole number of cycles T with T*f a multiple of p.
func scaledPeriod(p int64, f Frac) int64 {
	pq := p * f.d
	return pq / gcd(pq, f.n)
}

func sortHaps(hs []hap) {
	sort.SliceStable(hs, func(i, j int) bool { return hs[i].whole.Begin.Less(hs[j].whole.Begin) })
}
