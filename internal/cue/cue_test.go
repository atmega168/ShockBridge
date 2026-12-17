package cue

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func compile(t *testing.T, src string, o Options) []Event {
	t.Helper()
	c, err := Parse(src)
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	evs, err := c.Compile(o)
	if err != nil {
		t.Fatalf("compile %q: %v", src, err)
	}
	return evs
}

func show(evs []Event) string {
	var b []string
	for _, e := range evs {
		s := fmt.Sprintf("%c%d@%d-%d", e.Mode, e.From, e.StartMs, e.EndMs)
		if e.To != e.From {
			s = fmt.Sprintf("%c%d>%d@%d-%d", e.Mode, e.From, e.To, e.StartMs, e.EndMs)
		}
		if e.Channel != "" {
			s = e.Channel + ":" + s
		}
		b = append(b, s)
	}
	return strings.Join(b, " ")
}

func TestSpecWorkedExample(t *testing.T) {
	// "hit" from the spec: the step at 750-875 ms rounds up to 900.
	got := show(compile(t, "S30 ~ S30 [S50 S50]", Options{}))
	want := "S30@0-250 S30@500-750 S50@750-900 S50@900-1000"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestOperators(t *testing.T) {
	cases := []struct {
		src   string
		loops int
		want  string
	}{
		{"S30 S30 . V40 V40 V40", 1, "S30@0-250 S30@250-500 V40@500-650 V40@650-850 V40@850-1000"},
		{"<S20 S40 S60>", 1, "S20@0-1000 S40@1000-2000 S60@2000-3000"},
		{"V40*4", 1, "V40@0-250 V40@250-500 V40@500-750 V40@750-1000"},
		{"[S20 S40]/2", 1, "S20@0-1000 S40@1000-2000"},
		{"S30!3 ~", 1, "S30@0-250 S30@250-500 S30@500-750"},
		{"S30 ! ~", 1, "S30@0-350 S30@350-650"},
		{"S40@3 ~", 1, "S40@0-750"},
		{"S40 _ _ ~", 1, "S40@0-750"},
		{"[S30 ~, V20*2]", 1, "S30@0-500 V20@0-500 V20@500-1000"},
		{"S25(3,8)", 1, "S25@0-150 S25@400-500 S25@750-900"},
		{"{S30 V40 ~}%4", 1, "S30@0-250 V40@250-500 S30@750-1000 V40@1000-1250 S30@1500-1750 V40@1750-2000 S30@2250-2500 V40@2500-2750"},
		{"V60t2", 1, "V60@0-250 V60@500-750"},
		{"S10>80", 1, "S10>80@0-1000"},
		{"S30+250 ~", 1, "S30@250-500"},
		{"B ~", 1, "B100@0-500"},
		{"V0 S30", 1, "S30@500-1000"},
		{"S30 ~", 2, "S30@0-500 S30@1000-1500"},
	}
	for _, tc := range cases {
		got := show(compile(t, tc.src, Options{Loops: tc.loops}))
		if got != tc.want {
			t.Errorf("%s\n got  %s\n want %s", tc.src, got, tc.want)
		}
	}
}

func TestChannels(t *testing.T) {
	c, err := Parse("a: S30 ~ S30 ~ , b: ~ V40*4")
	if err != nil {
		t.Fatal(err)
	}
	if !c.Named() || len(c.Channels) != 2 || c.Channels[1].Name != "b" {
		t.Fatalf("channels %+v", c.Channels)
	}
	got := show(compile(t, "a: S30 ~ , b: ~ V40", Options{}))
	if got != "a:S30@0-500 b:V40@500-1000" {
		t.Fatal(got)
	}
	if _, err := Parse("a: S30, V40"); err == nil {
		t.Fatal("mixed named and unnamed parts should fail")
	}
}

func TestPeriod(t *testing.T) {
	cases := map[string]int64{
		"S30 ~":              1,
		"<S20 S40 S60>":      3,
		"[S20 S40]/2":        2,
		"<S1 S2> <S3 S4 S5>": 6,
		"S30*1.5":            2,
		"{S30 V40 ~}%4":      3,
		"<S1 S2>*2":          1,
	}
	for src, want := range cases {
		c, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := c.Period(); got != want {
			t.Errorf("%s: period %d, want %d", src, got, want)
		}
	}
}

func TestWorstCase(t *testing.T) {
	// Worst case: every ? fires and | takes the higher-dose option.
	got := show(compile(t, "S30?0.9 [V60 | S50]", Options{Worst: true}))
	if got != "S30@0-500 S50@500-1000" {
		t.Fatal(got)
	}
	// Random rolls are deterministic for a seed.
	a := show(compile(t, "S30?*8", Options{Seed: 1, Loops: 4}))
	b := show(compile(t, "S30?*8", Options{Seed: 1, Loops: 4}))
	if a != b || a == "" {
		t.Fatalf("not deterministic: %q vs %q", a, b)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]int{
		"S30 [S50":  9,
		"S":         2,
		"S101":      2,
		"S30 X":     5,
		"S30>>5":    4,
		"V40t0":     5,
		"S30 ~ _x":  8,
		"S30(5,3)":  5,
		"S30?2":     5,
		"S30>80>90": 7,
	}
	for src, col := range cases {
		_, err := Parse(src)
		var pe *ParseError
		if !errors.As(err, &pe) {
			t.Errorf("%q: expected a parse error, got %v", src, err)
			continue
		}
		if pe.Col != col {
			t.Errorf("%q: col %d (%s), want %d", src, pe.Col, pe.Msg, col)
		}
	}
}
