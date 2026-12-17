package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/atmega168/ShockBridge/internal/secrets"
)

func sample() *Settings {
	return &Settings{
		Accounts: []Account{
			{ID: "home", Name: "Home", Service: OpenShock},
			{ID: "ps", Name: "PiShock main", Service: PiShock},
		},
		Devices: []Device{
			{Num: 1, Name: "Arm", Service: OpenShock, Comm: CommHTTP, Account: "home", ShockerID: "uuid", CapShock: 60, CapVibrate: 100, DoseBudget: 60, Cooldown: 1},
			{Num: 2, Name: "Thigh", Service: PiShock, Comm: CommHTTP, Account: "ps", ShockerID: "123", CapShock: 40, CapVibrate: 100, DoseBudget: 60, Cooldown: 1},
		},
		Groups: []Group{{Name: "all", Devices: []int{1, 2}}},
	}
}

func TestSaveLoadBuild(t *testing.T) {
	keyring.MockInit()
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := sample().Save(path); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Build(secrets.Keyring{}, "ShockBridge/test"); err == nil || !strings.Contains(err.Error(), "no key") {
		t.Fatalf("want missing key error, got %v", err)
	}
	secrets.Keyring{}.Set("account:home", "t1")
	secrets.Keyring{}.Set("account:ps", "k2")
	devs, err := s.Build(secrets.Keyring{}, "ShockBridge/test")
	if err != nil || len(devs) != 2 || devs[0].Caps.Shock != 60 {
		t.Fatalf("%v %+v", err, devs)
	}
}

func TestValidate(t *testing.T) {
	s := sample()
	s.Devices[1].Account = "home" // OpenShock account on a PiShock device
	if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "account \"home\" is openshock") {
		t.Fatal(err)
	}
	s = sample()
	s.Devices[0].Comm = CommSerial
	s.Devices[0].Account = ""
	if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "serial_port") {
		t.Fatal(err)
	}
	s = sample()
	s.Groups[0].Devices = []int{9}
	if err := s.Validate(); err == nil {
		t.Fatal("unknown group device should fail")
	}
}
