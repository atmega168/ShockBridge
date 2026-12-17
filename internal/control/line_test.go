package control

import (
	"errors"
	"testing"
)

func TestParse(t *testing.T) {
	cmd, err := Parse(`pl S1 d1,2 L2 N7 ; play slot 1 twice`)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Code != "PL" || cmd.ID == nil || *cmd.ID != 7 {
		t.Fatalf("got %+v", cmd)
	}
	if v := cmd.Words['S']; v.Kind != KindNumber || v.Num != 1 {
		t.Errorf("S = %+v", v)
	}
	if v := cmd.Words['D']; v.Kind != KindList || len(v.List) != 2 || v.List[1] != 2 {
		t.Errorf("D = %+v", v)
	}
	if cmd.Has('N') {
		t.Error("N must not be a word")
	}
}

func TestParseStringsAndModes(t *testing.T) {
	cmd, err := Parse(`CW C"hit" W"Big \"hit\"" B"S30 ~ S30 [S50 S50]" (inline) T1000`)
	if err != nil {
		t.Fatal(err)
	}
	if got := cmd.Words['W'].Str; got != `Big "hit"` {
		t.Errorf("W = %q", got)
	}
	if got := cmd.Words['B'].Str; got != "S30 ~ S30 [S50 S50]" {
		t.Errorf("B = %q", got)
	}
	if cmd.Words['T'].Num != 1000 {
		t.Errorf("T = %v", cmd.Words['T'])
	}
	cmd, err = Parse("DC D1 Ms V60")
	if err != nil || cmd.Words['M'].Mode != 'S' {
		t.Fatalf("mode: %+v %v", cmd, err)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]int{
		`P`:        EMalformed,
		`PLX S1`:   EMalformed,
		`CW C"hit`: EMalformed,
		`PL S1 S2`: EBadWord,
		`PL S1x`:   EBadWord,
		`PL N1.5`:  EBadWord,
		`DC D1 MX`: EBadWord,
		`PL 1`:     EBadWord,
	}
	for line, want := range cases {
		_, err := Parse(line)
		var e *Error
		if !errors.As(err, &e) || e.Code != want {
			t.Errorf("%q: got %v, want E%d", line, err, want)
		}
	}
}

func TestCommentOnly(t *testing.T) {
	cmd, err := Parse("   ; nothing")
	if cmd != nil || err != nil {
		t.Fatalf("got %v %v", cmd, err)
	}
}

func TestReplies(t *testing.T) {
	id := int64(8)
	if got := Err(&id, &Error{Code: 6, Msg: "device not found D9"}); got != "err E6 N8 device not found D9" {
		t.Error(got)
	}
	if got := OK(nil, "dose:27.5", "fits:1"); got != "ok dose:27.5 fits:1" {
		t.Error(got)
	}
	if got := Quote(`a "b" \c`); got != `"a \"b\" \\c"` {
		t.Error(got)
	}
}
