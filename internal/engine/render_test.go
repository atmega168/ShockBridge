package engine

import (
	"math"
	"testing"
	"time"

	"github.com/atmega168/ShockBridge/internal/cue"
)

func events(t *testing.T, src string, loops int) []cue.Event {
	t.Helper()
	c, err := cue.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	evs, err := c.Compile(cue.Options{Loops: loops})
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

var full = Levels{SlotMax: 100, Intensity: 100, Global: 100}

func TestSpecDoseTable(t *testing.T) {
	// Spec worked example: cap 60, slot max 80 clamp, one cycle of "hit".
	lv := Levels{SlotMax: 80, Handling: Clamp, Intensity: 100, Global: 100}
	segs, notes := Render(events(t, "S30 ~ S30 [S50 S50]", 1), 50, lv, Caps{Shock: 60, Vibrate: 100})
	want := []Segment{
		{cue.Shock, 0, 250, 30, 18},
		{cue.Shock, 500, 750, 30, 18},
		{cue.Shock, 750, 900, 50, 30},
		{cue.Shock, 900, 1000, 50, 30},
	}
	if len(segs) != len(want) || len(notes) != 0 {
		t.Fatalf("segs %+v notes %+v", segs, notes)
	}
	for i := range want {
		if segs[i] != want[i] {
			t.Errorf("seg %d = %+v, want %+v", i, segs[i], want[i])
		}
	}
	if d := TotalDose(segs); math.Abs(d-27.5) > 1e-9 {
		t.Errorf("dose %v, want 27.5", d)
	}
	segs, _ = Render(events(t, "S30 ~ S30 [S50 S50]", 2), 50, lv, Caps{Shock: 60})
	if d := TotalDose(segs); math.Abs(d-55) > 1e-9 {
		t.Errorf("two loops dose %v, want 55 (spec PV)", d)
	}
}

func TestMinIntervalDrops(t *testing.T) {
	// On an OpenShock HTTP device (300 ms) every step of "hit" is dropped.
	segs, notes := Render(events(t, "S30 ~ S30 [S50 S50]", 1), 300, full, Caps{Shock: 100})
	if len(segs) != 0 || len(notes) != 4 || notes[0].Kind != "drop" {
		t.Fatalf("segs %+v notes %+v", segs, notes)
	}
}

func TestRampStaircase(t *testing.T) {
	segs, _ := Render(events(t, "V0>100", 1), 250, full, Caps{Vibrate: 100})
	var got []int
	for _, s := range segs {
		got = append(got, s.Value)
	}
	want := []int{13, 38, 63, 88}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestLayerMerge(t *testing.T) {
	segs, _ := Render(events(t, "[S30 ~, V80 V80]", 1), 50, full, Caps{Shock: 100, Vibrate: 100})
	if len(segs) != 2 || segs[0].Mode != cue.Shock || segs[1].Mode != cue.Vibrate || segs[1].StartMs != 500 {
		t.Fatalf("%+v", segs)
	}
}

func TestScaleAndClamp(t *testing.T) {
	lv := Levels{SlotMax: 50, Handling: Scale, CuePeak: 100, Intensity: 100, Global: 100}
	if p, c := lv.Percent(80); p != 40 || c {
		t.Errorf("scale: %v %v", p, c)
	}
	lv.Handling = Clamp
	if p, c := lv.Percent(80); p != 50 || !c {
		t.Errorf("clamp: %v %v", p, c)
	}
	lv = Levels{SlotMax: 100, Intensity: 50, Global: 80}
	if p, _ := lv.Percent(100); p != 40 {
		t.Errorf("intensity: %v", p)
	}
}

func TestBucket(t *testing.T) {
	t0 := time.Unix(0, 0)
	b := &Bucket{Budget: 60, Rate: 1}
	if got := b.Take(t0, 55); got != 55 {
		t.Fatal(got)
	}
	if got := b.Used(t0.Add(2 * time.Second)); got != 53 {
		t.Fatalf("used %v, want 53 (spec)", got)
	}
	if got := b.Take(t0.Add(2*time.Second), 27.5); got != 7 {
		t.Fatalf("took %v, want 7", got)
	}
}
