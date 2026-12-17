// Package bridge wires settings, secrets, the engine and the server together.
// Both the headless build and every GUI shell use it.
package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/atmega168/ShockBridge/internal/config"
	"github.com/atmega168/ShockBridge/internal/control"
	"github.com/atmega168/ShockBridge/internal/engine"
	"github.com/atmega168/ShockBridge/internal/secrets"
	"github.com/atmega168/ShockBridge/internal/server"
)

// DefaultListen is the control API address when the settings name none.
const DefaultListen = "127.0.0.1:47170"

// LogLine is one entry of the activity log.
type LogLine struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// Bridge is a running bridge.
type Bridge struct {
	Path   string
	Eng    *engine.Engine
	Srv    *server.Server
	Store  secrets.Store
	Log    *slog.Logger
	Listen string

	mu         sync.Mutex
	settings   *config.Settings
	deviceErrs map[int]string
	logs       []LogLine
	logSubs    map[int]func(LogLine)
	nextSub    int
	names      sync.Map // device number -> name, for the activity log
}

func (b *Bridge) deviceName(n int) string {
	if v, ok := b.names.Load(n); ok {
		return v.(string)
	}
	return fmt.Sprintf("device %d", n)
}

// Open loads settings and the cue library and starts the devices. A device
// that cannot start is skipped and its error is kept for display.
func Open(path string, log *slog.Logger) (*Bridge, error) {
	s, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	b := &Bridge{
		Path: path, Eng: engine.New(), Store: secrets.Fallback{Primary: secrets.Keyring{}},
		Log: log, settings: s, deviceErrs: map[int]string{}, logSubs: map[int]func(LogLine){},
	}
	b.Srv = server.New(b.Eng, log)
	b.Listen = s.Listen
	if b.Listen == "" {
		b.Listen = DefaultListen
	}
	for _, d := range s.Devices {
		b.startDevice(d)
	}
	for _, g := range s.Groups {
		_ = b.Eng.SetGroup(g.Name, g.Devices)
	}
	if text, err := os.ReadFile(config.CuesPath(path)); err == nil {
		if _, err := b.Eng.ImportCues(string(text)); err != nil {
			b.addLog("Cue library: " + err.Error())
		}
	}
	b.Eng.RestoreSlots(s.Slots)
	b.Eng.Subscribe(func(line string) { b.addLog(describe(line, b.deviceName)) })
	return b, nil
}

func (b *Bridge) userAgent() string { return "ShockBridge/" + b.Eng.Version }

func (b *Bridge) startDevice(d config.Device) {
	dc, err := b.settings.BuildDevice(d, b.Store, b.userAgent())
	if err != nil {
		b.deviceErrs[d.Num] = err.Error()
		b.Log.Warn("device not started", "device", d.Num, "err", err)
		return
	}
	delete(b.deviceErrs, d.Num)
	b.names.Store(d.Num, d.Name)
	b.Eng.AddDevice(dc)
}

// Serve runs the control API server until ctx ends.
func (b *Bridge) Serve(ctx context.Context) error { return b.Srv.ListenAndServe(ctx, b.Listen) }

// Close stops all output.
func (b *Bridge) Close() { b.Eng.Close() }

// Exec runs one control API line with app rights and returns the reply.
func (b *Bridge) Exec(line string) string {
	c, err := control.Parse(line)
	if err != nil {
		return control.Err(nil, err.(*control.Error))
	}
	if c == nil {
		return "ok"
	}
	kv, cerr := b.Eng.Exec(c)
	if cerr != nil {
		return control.Err(c.ID, cerr)
	}
	b.saveQuietly()
	return control.OK(c.ID, kv...)
}

// Settings returns a copy of the settings.
func (b *Bridge) Settings() config.Settings {
	b.mu.Lock()
	defer b.mu.Unlock()
	return *b.settings
}

// DeviceError returns why a configured device did not start, if it did not.
func (b *Bridge) DeviceError(num int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.deviceErrs[num]
}

// Save writes settings (with groups and slots) and the cue library.
func (b *Bridge) Save() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.saveLocked()
}

func (b *Bridge) saveLocked() error {
	b.settings.Slots = b.Eng.SaveSlots()
	groups := b.Eng.Groups()
	b.settings.Groups = nil
	saved := map[int]bool{}
	for _, d := range b.settings.Devices {
		saved[d.Num] = true
	}
	for _, name := range engine.Sorted(groups) {
		// Test devices (-mock) are not saved, so leave them out of saved groups.
		var nums []int
		for _, n := range groups[name] {
			if saved[n] {
				nums = append(nums, n)
			}
		}
		b.settings.Groups = append(b.settings.Groups, config.Group{Name: name, Devices: nums})
	}
	if err := b.settings.Save(b.Path); err != nil {
		return err
	}
	return os.WriteFile(config.CuesPath(b.Path), []byte(b.Eng.ExportCues()), 0o600)
}

func (b *Bridge) saveQuietly() {
	if err := b.Save(); err != nil {
		b.Log.Error("saving settings", "err", err)
	}
}

// SaveAccount adds or updates an account. An empty secret keeps the stored one.
func (b *Bridge) SaveAccount(a config.Account, secret string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := *b.settings
	next.Accounts = slices.Clone(b.settings.Accounts)
	if i := slices.IndexFunc(next.Accounts, func(x config.Account) bool { return x.ID == a.ID }); i >= 0 {
		next.Accounts[i] = a
	} else {
		next.Accounts = append(next.Accounts, a)
	}
	if err := next.Validate(); err != nil {
		return err
	}
	if secret != "" {
		if err := b.Store.Set(a.SecretEntry(), secret); err != nil {
			return fmt.Errorf("could not save the key: %w", err)
		}
	}
	*b.settings = next
	if err := b.saveLocked(); err != nil {
		return err
	}
	b.restartDevicesOf(a.ID)
	return nil
}

// HasSecret reports whether an account has a stored key, and its masked tail.
func (b *Bridge) HasSecret(a config.Account) (bool, string) {
	s, err := b.Store.Get(a.SecretEntry())
	if err != nil || s == "" {
		return false, ""
	}
	return true, secrets.Mask(s)
}

// DeleteAccount removes an account that no device uses.
func (b *Bridge) DeleteAccount(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, d := range b.settings.Devices {
		if d.Account == id {
			return fmt.Errorf("device %s uses this account", d.Name)
		}
	}
	b.settings.Accounts = slices.DeleteFunc(b.settings.Accounts, func(x config.Account) bool { return x.ID == id })
	_ = b.Store.Delete(config.Account{ID: id}.SecretEntry())
	return b.saveLocked()
}

func (b *Bridge) restartDevicesOf(account string) {
	for _, d := range b.settings.Devices {
		if d.Account == account {
			b.Eng.RemoveDevice(d.Num)
			b.startDevice(d)
		}
	}
	for _, g := range b.settings.Groups {
		_ = b.Eng.SetGroup(g.Name, g.Devices)
	}
}

// SaveDevice adds or updates a device and restarts it. Its groups are kept.
func (b *Bridge) SaveDevice(d config.Device) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.settings.Slots = b.Eng.SaveSlots()
	groups := b.Eng.Groups()
	next := *b.settings
	next.Devices = slices.Clone(b.settings.Devices)
	if i := slices.IndexFunc(next.Devices, func(x config.Device) bool { return x.Num == d.Num }); i >= 0 {
		next.Devices[i] = d
	} else {
		next.Devices = append(next.Devices, d)
	}
	if err := next.Validate(); err != nil {
		return err
	}
	*b.settings = next
	b.Eng.RemoveDevice(d.Num)
	b.startDevice(d)
	for name, nums := range groups {
		_ = b.Eng.SetGroup(name, nums)
	}
	return b.saveLocked()
}

// DeleteDevice stops and removes a device.
func (b *Bridge) DeleteDevice(num int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Eng.RemoveDevice(num)
	delete(b.deviceErrs, num)
	b.settings.Devices = slices.DeleteFunc(b.settings.Devices, func(x config.Device) bool { return x.Num == num })
	return b.saveLocked()
}

// SetHotkey stores the Stop all hotkey.
func (b *Bridge) SetHotkey(keys string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.settings.StopAllHotkey = keys
	return b.saveLocked()
}

// Logs returns recent activity, oldest first.
func (b *Bridge) Logs() []LogLine {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.logs)
}

// OnLog calls fn for each new activity line until the returned func is called.
func (b *Bridge) OnLog(fn func(LogLine)) func() {
	b.mu.Lock()
	b.nextSub++
	id := b.nextSub
	b.logSubs[id] = fn
	b.mu.Unlock()
	return func() { b.mu.Lock(); delete(b.logSubs, id); b.mu.Unlock() }
}

func (b *Bridge) addLog(text string) {
	if text == "" {
		return
	}
	l := LogLine{At: time.Now(), Text: text}
	b.mu.Lock()
	b.logs = append(b.logs, l)
	if len(b.logs) > 1000 {
		b.logs = b.logs[len(b.logs)-1000:]
	}
	subs := make([]func(LogLine), 0, len(b.logSubs))
	for _, fn := range b.logSubs {
		subs = append(subs, fn)
	}
	b.mu.Unlock()
	for _, fn := range subs {
		fn(l)
	}
}

// ErrNoTarget is returned when a slot is triggered without a device or group.
var ErrNoTarget = errors.New("choose a device or group for this slot first")
