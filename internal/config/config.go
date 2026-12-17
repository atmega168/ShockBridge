// Package config loads the settings file: accounts, devices and groups.
// Secrets are never in this file; each account names a keyring entry.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atmega168/ShockBridge/internal/device"
	"github.com/atmega168/ShockBridge/internal/device/openshock"
	"github.com/atmega168/ShockBridge/internal/device/pishock"
	"github.com/atmega168/ShockBridge/internal/engine"
	"github.com/atmega168/ShockBridge/internal/secrets"
)

// Services.
const (
	PiShock   = "pishock"
	OpenShock = "openshock"
)

// Comm methods.
const (
	CommHTTP   = "http"   // cloud HTTP
	CommStream = "stream" // PiShock broker or OpenShock Live Control (not yet)
	CommSerial = "serial" // USB serial to the hub (not yet)
)

// Settings is the whole settings file.
type Settings struct {
	Listen   string    `json:"listen,omitempty"` // default 127.0.0.1:47170
	Accounts []Account `json:"accounts"`
	Devices  []Device  `json:"devices"`
	Groups   []Group   `json:"groups,omitempty"`

	StopAllHotkey string             `json:"stop_all_hotkey,omitempty"` // for example CmdOrCtrl+Shift+X
	Slots         []engine.SlotState `json:"slots,omitempty"`
}

// Account is one login to a service. Many accounts per service are allowed.
type Account struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Service  string `json:"service"`            // pishock or openshock
	BaseURL  string `json:"base_url,omitempty"` // self-hosted OpenShock
	Username string `json:"username,omitempty"` // PiShock broker login (later)
}

// SecretEntry is the keyring entry holding the account's API key or token.
func (a Account) SecretEntry() string { return "account:" + a.ID }

// Device is one shocker.
type Device struct {
	Num        int     `json:"num"`
	Name       string  `json:"name"`
	Service    string  `json:"service"`
	Comm       string  `json:"comm"`
	Account    string  `json:"account,omitempty"`     // account ID; required unless serial
	ShockerID  string  `json:"shocker_id,omitempty"`  // service shocker ID
	ShareCode  string  `json:"share_code,omitempty"`  // PiShock share code instead of an owned shocker
	SerialPort string  `json:"serial_port,omitempty"` // serial only
	CapShock   int     `json:"cap_shock"`             // 0-100 of the service range
	CapVibrate int     `json:"cap_vibrate"`           // 0-100 of the service range
	IntervalMs int     `json:"min_interval_ms,omitempty"`
	MaxCueMs   int     `json:"max_cue_ms,omitempty"`
	DoseBudget float64 `json:"dose_budget"`   // %-seconds
	Cooldown   float64 `json:"cooldown_rate"` // %-seconds per second
}

// Group is a named set of device numbers.
type Group struct {
	Name    string `json:"name"`
	Devices []int  `json:"devices"`
}

// DefaultPath is settings.json in the user's config folder.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ShockBridge", "settings.json"), nil
}

// Load reads and validates a settings file. A missing file gives empty settings.
func Load(path string) (*Settings, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Settings{}, nil
	}
	if err != nil {
		return nil, err
	}
	var s Settings
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &s, s.Validate()
}

// Save writes the settings file atomically.
func (s *Settings) Save(path string) error {
	if err := s.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Validate checks references and the account-service rule.
func (s *Settings) Validate() error {
	accounts := map[string]Account{}
	for _, a := range s.Accounts {
		if a.ID == "" {
			return fmt.Errorf("account %q has no id", a.Name)
		}
		if _, dup := accounts[a.ID]; dup {
			return fmt.Errorf("account id %q used twice", a.ID)
		}
		if a.Service != PiShock && a.Service != OpenShock {
			return fmt.Errorf("account %q: service must be pishock or openshock", a.ID)
		}
		accounts[a.ID] = a
	}
	nums := map[int]bool{}
	for _, d := range s.Devices {
		if d.Num < 1 || nums[d.Num] {
			return fmt.Errorf("device %q: num must be unique and at least 1", d.Name)
		}
		nums[d.Num] = true
		if d.Service != PiShock && d.Service != OpenShock {
			return fmt.Errorf("device %d: service must be pishock or openshock", d.Num)
		}
		switch d.Comm {
		case CommSerial:
			if d.SerialPort == "" {
				return fmt.Errorf("device %d: serial needs serial_port", d.Num)
			}
		case CommHTTP, CommStream:
			a, ok := accounts[d.Account]
			if !ok {
				return fmt.Errorf("device %d: account %q not found", d.Num, d.Account)
			}
			if a.Service != d.Service {
				return fmt.Errorf("device %d: account %q is %s, device is %s", d.Num, a.ID, a.Service, d.Service)
			}
			if d.ShockerID == "" && d.ShareCode == "" {
				return fmt.Errorf("device %d: needs shocker_id or share_code", d.Num)
			}
			if d.ShareCode != "" && d.Service != PiShock {
				return fmt.Errorf("device %d: share_code is PiShock only", d.Num)
			}
		default:
			return fmt.Errorf("device %d: comm must be http, stream or serial", d.Num)
		}
		if d.CapShock < 0 || d.CapShock > 100 || d.CapVibrate < 0 || d.CapVibrate > 100 {
			return fmt.Errorf("device %d: caps must be 0 to 100", d.Num)
		}
	}
	for _, g := range s.Groups {
		for _, n := range g.Devices {
			if !nums[n] {
				return fmt.Errorf("group %q: device %d not found", g.Name, n)
			}
		}
	}
	return nil
}

// Build creates engine devices with their drivers. Secrets come from store.
func (s *Settings) Build(store secrets.Store, userAgent string) ([]engine.DeviceConfig, error) {
	var out []engine.DeviceConfig
	for _, d := range s.Devices {
		dc, err := s.BuildDevice(d, store, userAgent)
		if err != nil {
			return nil, err
		}
		out = append(out, dc)
	}
	return out, nil
}

// BuildDevice creates one engine device with its driver.
func (s *Settings) BuildDevice(d Device, store secrets.Store, userAgent string) (engine.DeviceConfig, error) {
	var acc Account
	for _, a := range s.Accounts {
		if a.ID == d.Account {
			acc = a
		}
	}
	drv, err := driverFor(d, acc, store, userAgent)
	if err != nil {
		return engine.DeviceConfig{}, fmt.Errorf("device %d (%s): %w", d.Num, d.Name, err)
	}
	return engine.DeviceConfig{
		Num: d.Num, Name: d.Name, Driver: drv,
		MinIntervalMs: d.IntervalMs, MaxCueMs: d.MaxCueMs,
		Caps:       engine.Caps{Shock: d.CapShock, Vibrate: d.CapVibrate},
		DoseBudget: d.DoseBudget, CooldownRate: d.Cooldown,
	}, nil
}

// CuesPath is the cue library file next to the settings file.
func CuesPath(settingsPath string) string {
	return filepath.Join(filepath.Dir(settingsPath), "cues.txt")
}

func driverFor(d Device, a Account, store secrets.Store, ua string) (device.Driver, error) {
	if d.Comm != CommHTTP {
		return nil, fmt.Errorf("comm %q is not supported yet", d.Comm)
	}
	secret, err := store.Get(a.SecretEntry())
	if err != nil {
		return nil, fmt.Errorf("no key for account %q: %w", a.ID, err)
	}
	client := &httpClient
	switch d.Service {
	case OpenShock:
		return &openshock.HTTP{BaseURL: a.BaseURL, Token: secret, ShockerID: d.ShockerID, UserAgent: ua, Name: "ShockBridge", Client: client}, nil
	case PiShock:
		return &pishock.HTTP{APIKey: secret, ShockerID: d.ShockerID, ShareCode: d.ShareCode, UserAgent: ua, Name: "ShockBridge", Client: client}, nil
	}
	return nil, fmt.Errorf("unknown service %q", d.Service)
}
