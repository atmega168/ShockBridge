package engine

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atmega168/ShockBridge/internal/control"
	"github.com/atmega168/ShockBridge/internal/device"
	"github.com/atmega168/ShockBridge/internal/device/mock"
)

type harness struct {
	t   *testing.T
	e   *Engine
	mu  sync.Mutex
	evs []string
}

func newHarness(t *testing.T, n int) (*harness, []*mock.Driver) {
	h := &harness{t: t, e: New()}
	var drivers []*mock.Driver
	for i := 1; i <= n; i++ {
		m := mock.New(device.Caps{MinInterval: 50 * time.Millisecond, CanStop: true})
		drivers = append(drivers, m)
		h.e.AddDevice(DeviceConfig{Num: i, Name: "dev", Driver: m, Caps: Caps{Shock: 100, Vibrate: 100}, DoseBudget: 1000, CooldownRate: 1})
	}
	h.e.Subscribe(func(l string) { h.mu.Lock(); h.evs = append(h.evs, l); h.mu.Unlock() })
	t.Cleanup(h.e.Close)
	return h, drivers
}

// do runs a line and returns "ok ..." or "err ...".
func (h *harness) do(line string) string {
	h.t.Helper()
	c, err := control.Parse(line)
	if err != nil {
		return "err " + err.Error()
	}
	kv, cerr := h.e.Exec(c)
	if cerr != nil {
		return control.Err(nil, cerr)
	}
	return control.OK(nil, kv...)
}

func (h *harness) must(line, want string) {
	h.t.Helper()
	if got := h.do(line); got != want {
		h.t.Fatalf("%s\n got  %s\n want %s", line, got, want)
	}
}

func (h *harness) waitEvent(prefix string) {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		for _, l := range h.evs {
			if strings.HasPrefix(l, prefix) {
				h.mu.Unlock()
				return
			}
		}
		h.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatalf("no event %q; got %v", prefix, h.evs)
}

func TestSpecExampleCommands(t *testing.T) {
	h, _ := newHarness(t, 3)
	h.must("DA D1 E1", "ok")
	h.must("DI D1 V50", "ok")
	h.must("DC D1 MS V60", "ok")
	h.must("DB D1 V60", "ok")
	h.must("DR D1 V1", "ok")
	h.must(`CW C"hit" T1000 B"S30 ~ S30 [S50 S50]"`, "ok period:1")
	h.must(`SL S1 C"hit" V80 H0`, "ok")
	h.must("PV S1 D1 L2", "ok dose:55.0 free:60.0 fits:1")
	h.must("PD S1 D1", "ok D1 S18@0-250 S18@500-750 S30@750-900 S30@900-1000")
	h.must(`GS G"thighs" D2,3`, "ok")
	h.must(`DA G"thighs" E1`, "ok")
	h.must(`CW C"pingpong" B"a: S30 ~ S30 ~ , b: ~ V40*4"`, "ok period:1")
	h.must(`SL S2 C"pingpong"`, "ok")
	h.must(`PD S2 A"a=D1 b=Gthighs"`, "ok D1 S18@0-250 S18@500-750 D2 V40@500-650 V40@650-750 V40@750-900 V40@900-1000 D3 V40@500-650 V40@650-750 V40@750-900 V40@900-1000")
}

func TestErrors(t *testing.T) {
	h, _ := newHarness(t, 1)
	h.must("ZZ", "err E2 unknown code ZZ")
	h.must("PL S1 D1", "err E13 slot S1 is empty")
	h.must(`CW C"x" B"S30 ["`, "err E5 col:6 expected a step")
	h.must(`SW S1 B"S30"`, "ok")
	h.must("PL S1 D1", "err E9 device D1 is disarmed")
	h.must("PL S1 D9", "err E6 device not found D9")
	h.must("SR S1", "err E16 slot S1 was not loaded from the library")
	h.must("PL S1 D1 Q1", "err E3 Q not used by PL")
	h.e.SetLocked(1, true)
	h.must(`SW S1 B"S40"`, "err E15 slot S1 is locked")
	h.must("DA D1 E1", "ok")
	h.must("DL D1 V500", "ok")
	h.must("PL S1 D1 L2", "err E8 cue length 2000 ms is over D1 max 500 ms")
	h.must("BO V1", "ok")
	h.must("DB D1 V10", "ok")
	h.must("DL D1 V0", "ok")
	h.must("PL S1 D1", "err E7 dose budget exceeded D1 need:30.0 free:10.0")
}

func TestPlaySendsToDevice(t *testing.T) {
	h, drivers := newHarness(t, 1)
	h.must("DA D1 E1", "ok")
	h.must(`SW S1 T200 B"S30 V40"`, "ok")
	start := time.Now()
	h.must("PL S1 D1", "ok")
	h.waitEvent(`ev end S1`)
	calls := drivers[0].Calls()
	if len(calls) != 2 {
		t.Fatalf("calls %+v", calls)
	}
	if calls[0].Op != device.Shock || calls[0].Value != 30 || calls[0].Duration != 100*time.Millisecond {
		t.Errorf("first %+v", calls[0])
	}
	if calls[1].Op != device.Vibrate || calls[1].Value != 40 {
		t.Errorf("second %+v", calls[1])
	}
	if off := calls[1].At.Sub(start); off < 90*time.Millisecond || off > 160*time.Millisecond {
		t.Errorf("second command at %v, want about 100 ms", off)
	}
}

func TestDoseStopsShockAtLimit(t *testing.T) {
	h, drivers := newHarness(t, 1)
	h.must("DA D1 E1", "ok")
	h.must("DB D1 V2", "ok") // 2 %-seconds: S50 for 40 ms fits, rounded to grid
	h.must("DR D1 V0", "ok")
	h.must(`SW S1 T300 B"S50 S50 S50"`, "ok")
	h.must("PL S1 D1", "ok")
	h.waitEvent("ev end S1")
	h.waitEvent("ev dose S1")
	if n := len(drivers[0].Calls()); n != 1 {
		t.Fatalf("want 1 shock before the limit, got %d: %+v", n, drivers[0].Calls())
	}
}

func TestStopAllKeepsArmed(t *testing.T) {
	h, _ := newHarness(t, 1)
	h.must("DA D1 E1", "ok")
	h.must(`SW S1 T5000 B"V20"`, "ok")
	h.must("PL S1 D1", "ok")
	h.waitEvent("ev start S1")
	h.must("XX", "ok")
	h.waitEvent("ev stopall")
	if got := h.do("DQ D1"); !strings.Contains(got, "armed:1 playing:0") {
		t.Fatal(got)
	}
}

func TestRepeatUntilStopped(t *testing.T) {
	h, drivers := newHarness(t, 1)
	h.must("DA D1 E1", "ok")
	h.must(`CW C"buzz" T100 L0 B"V30"`, "ok period:1")
	h.must(`SL S1 C"buzz"`, "ok")
	if got := h.do("SI S1"); !strings.Contains(got, "loops:0") {
		t.Fatalf("slot should copy the cue's loop count: %s", got)
	}
	h.must("PL S1 D1", "ok")
	time.Sleep(450 * time.Millisecond)
	h.must("PS S1", "ok")
	h.waitEvent("ev stop S1")
	n := len(drivers[0].Calls())
	if n < 3 {
		t.Fatalf("want several loops before stop, got %d calls", n)
	}
	time.Sleep(250 * time.Millisecond)
	if after := len(drivers[0].Calls()); after != n && after != n+1 { // +1: the stop itself
		t.Fatalf("still sending after stop: %d -> %d", n, after)
	}
}

func TestRepeatCutAtMaxCueLength(t *testing.T) {
	h, drivers := newHarness(t, 1)
	h.must("DA D1 E1", "ok")
	h.must("DL D1 V300", "ok")
	h.must(`SW S1 T100 L0 B"V30"`, "ok")
	h.must("PL S1 D1", "ok")
	h.waitEvent("ev end S1")
	if n := len(drivers[0].Calls()); n != 3 {
		t.Fatalf("want 3 loops in 300 ms, got %d", n)
	}
}

func TestStopOwnerTimeout(t *testing.T) {
	h, _ := newHarness(t, 2)
	h.must("DA D1,2 E1", "ok")
	h.must(`SW S1 T100 L0 B"V30"`, "ok")
	run := func(owner int, line string) {
		c, _ := control.Parse(line)
		if _, err := h.e.ExecAs(c, owner); err != nil {
			t.Fatal(err)
		}
	}
	run(7, "PL S1 D1")
	run(8, "PL S1 D2")
	h.waitEvent("ev start S1")
	if !h.e.StopOwner(7, true) {
		t.Fatal("owner 7 had a play")
	}
	h.waitEvent(`ev timeout S1 C"" D1`)
	if got := h.do("DQ D2"); !strings.Contains(got, "playing:1") {
		t.Fatalf("other client's play must keep running: %s", got)
	}
}
