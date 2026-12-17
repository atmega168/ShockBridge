package cue

import (
	"fmt"
	"math"
)

// Frac is an exact rational number of cycles. The denominator is always positive.
type Frac struct{ n, d int64 }

func gcd(a, b int64) int64 {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func lcm(a, b int64) int64 {
	if a == 0 || b == 0 {
		return 0
	}
	return a / gcd(a, b) * b
}

// F returns n/d in lowest terms.
func F(n, d int64) Frac {
	if d == 0 {
		panic("cue: zero denominator")
	}
	if d < 0 {
		n, d = -n, -d
	}
	g := gcd(n, d)
	if g == 0 {
		return Frac{0, 1}
	}
	return Frac{n / g, d / g}
}

// I returns the integer n as a Frac.
func I(n int64) Frac { return Frac{n, 1} }

// FracFromFloat converts a decimal from cue text (such as 1.5 or 0.25) exactly
// enough for timing: it is rounded to 1/1000.
func FracFromFloat(f float64) Frac { return F(int64(math.Round(f*1000)), 1000) }

func (a Frac) Add(b Frac) Frac { return F(a.n*b.d+b.n*a.d, a.d*b.d) }
func (a Frac) Sub(b Frac) Frac { return F(a.n*b.d-b.n*a.d, a.d*b.d) }
func (a Frac) Mul(b Frac) Frac { return F(a.n*b.n, a.d*b.d) }
func (a Frac) Div(b Frac) Frac { return F(a.n*b.d, a.d*b.n) }

// Cmp returns -1, 0 or 1.
func (a Frac) Cmp(b Frac) int {
	l, r := a.n*b.d, b.n*a.d
	switch {
	case l < r:
		return -1
	case l > r:
		return 1
	}
	return 0
}

func (a Frac) Less(b Frac) bool { return a.Cmp(b) < 0 }
func (a Frac) IsZero() bool     { return a.n == 0 }

// Floor returns the largest integer not above a.
func (a Frac) Floor() int64 {
	q := a.n / a.d
	if a.n%a.d != 0 && a.n < 0 {
		q--
	}
	return q
}

func (a Frac) Float() float64 { return float64(a.n) / float64(a.d) }

func (a Frac) String() string {
	if a.d == 1 {
		return fmt.Sprint(a.n)
	}
	return fmt.Sprintf("%d/%d", a.n, a.d)
}

func minF(a, b Frac) Frac {
	if a.Less(b) {
		return a
	}
	return b
}

func maxF(a, b Frac) Frac {
	if a.Less(b) {
		return b
	}
	return a
}

// Span is the half-open time range [Begin, End) in cycles.
type Span struct{ Begin, End Frac }

// cycles splits s at whole-cycle boundaries.
func (s Span) cycles() []Span {
	var out []Span
	b := s.Begin
	for b.Less(s.End) {
		next := I(b.Floor() + 1)
		e := minF(next, s.End)
		out = append(out, Span{b, e})
		b = e
	}
	return out
}

// intersect returns the overlap of s and o, and whether it is non-empty.
func (s Span) intersect(o Span) (Span, bool) {
	r := Span{maxF(s.Begin, o.Begin), minF(s.End, o.End)}
	return r, r.Begin.Less(r.End)
}
