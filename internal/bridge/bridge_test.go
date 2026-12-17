package bridge

import (
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/atmega168/ShockBridge/internal/config"
)

func TestPersistence(t *testing.T) {
	keyring.MockInit()
	path := filepath.Join(t.TempDir(), "settings.json")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	b, err := Open(path, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SaveAccount(config.Account{ID: "home", Name: "Home", Service: config.OpenShock}, "tok"); err != nil {
		t.Fatal(err)
	}
	d := config.Device{Num: 1, Name: "Arm", Service: config.OpenShock, Comm: config.CommHTTP, Account: "home", ShockerID: "u", CapShock: 50, CapVibrate: 100, DoseBudget: 60, Cooldown: 1}
	if err := b.SaveDevice(d); err != nil {
		t.Fatal(err)
	}
	if got := b.Exec(`CW C"hit" W"Hit" L0 B"S30 ~"`); got != "ok period:1" {
		t.Fatal(got)
	}
	b.Exec(`SL S2 C"hit"`)
	b.Eng.SetSlotTarget(2, []int{1}, "")
	b.Exec(`GS G"arms" D1`)
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	b.Close()

	b2, err := Open(path, log)
	if err != nil {
		t.Fatal(err)
	}
	defer b2.Close()
	if len(b2.Eng.Devices()) != 1 || b2.DeviceError(1) != "" {
		t.Fatalf("device not restored: %v %q", b2.Eng.Devices(), b2.DeviceError(1))
	}
	lib := b2.Eng.Library()
	if len(lib) != 1 || lib[0].Name != "Hit" || lib[0].Loops != 0 {
		t.Fatalf("library %+v", lib)
	}
	slots := b2.Eng.Slots()
	if len(slots) != 1 || slots[0].Num != 2 || slots[0].TargetDevices[0] != 1 {
		t.Fatalf("slots %+v", slots)
	}
	if line, _ := slots[0].TriggerLine(); line != "PL S2 D1" {
		t.Fatal(line)
	}
	if g := b2.Eng.Groups()["arms"]; len(g) != 1 {
		t.Fatalf("groups %v", b2.Eng.Groups())
	}
	if ok, mask := b2.HasSecret(config.Account{ID: "home"}); !ok || mask != "..." {
		t.Fatal(ok, mask)
	}
	if err := b2.DeleteAccount("home"); err == nil || !strings.Contains(err.Error(), "Arm") {
		t.Fatal(err)
	}
}

func TestDescribe(t *testing.T) {
	cases := map[string]string{
		`ev start S1 C"hit" D2`: "Slot 1 · hit started on Arm",
		`ev timeout S1 C"" D1`:  "Slot 1 stopped on device 1: the client went quiet",
		`ev stopall`:            "Stop all",
		`ev error S1 C"x" D1 msg:"openshock: offline"`: "Slot 1 · x on device 1: openshock: offline",
	}
	for in, want := range cases {
		name := func(n int) string {
			if n == 2 {
				return "Arm"
			}
			return fmt.Sprintf("device %d", n)
		}
		if got := describe(in, name); got != want {
			t.Errorf("%s\n got  %s\n want %s", in, got, want)
		}
	}
}
