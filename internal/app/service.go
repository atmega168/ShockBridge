//go:build !headless

package app

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atmega168/ShockBridge/internal/bridge"
	"github.com/atmega168/ShockBridge/internal/config"
	"github.com/atmega168/ShockBridge/internal/control"
	"github.com/atmega168/ShockBridge/internal/engine"
)

// Service is the API the GUI page calls. Every method runs with app rights.
type Service struct {
	b     *bridge.Bridge
	shell *Shell
}

// DeviceView is a configured device and its live state.
type DeviceView struct {
	config.Device
	Running  bool    `json:"running"`
	Error    string  `json:"error"`
	Armed    bool    `json:"armed"`
	Playing  bool    `json:"playing"`
	DoseUsed float64 `json:"doseUsed"`
	Mock     bool    `json:"mock"`
}

// AccountView is an account without its key.
type AccountView struct {
	config.Account
	HasKey  bool     `json:"hasKey"`
	KeyHint string   `json:"keyHint"`
	UsedBy  []string `json:"usedBy"`
}

// GroupView is a device group.
type GroupView struct {
	Name    string `json:"name"`
	Devices []int  `json:"devices"`
}

// SlotView is a cue slot.
type SlotView struct {
	engine.SlotState
	Playing bool `json:"playing"`
}

// ClientView is a connected client.
type ClientView struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Addr        string `json:"addr"`
	Since       string `json:"since"`
}

// SettingsView holds app settings.
type SettingsView struct {
	Listen       string `json:"listen"`
	Hotkey       string `json:"hotkey"`
	StartAtLogin bool   `json:"startAtLogin"`
	SettingsPath string `json:"settingsPath"`
}

// State is everything the page shows.
type State struct {
	Devices  []DeviceView        `json:"devices"`
	Accounts []AccountView       `json:"accounts"`
	Groups   []GroupView         `json:"groups"`
	Library  []engine.LibraryCue `json:"library"`
	Slots    []SlotView          `json:"slots"`
	Clients  []ClientView        `json:"clients"`
	Settings SettingsView        `json:"settings"`
	Logs     []bridge.LogLine    `json:"logs"`
	Paused   bool                `json:"paused"`
	Version  string              `json:"version"`
}

// State returns a snapshot for the page. logsAfter skips that many log lines.
func (s *Service) State(logsAfter int) State {
	st := State{}
	set := s.b.Settings()
	live := map[int]engine.DeviceInfo{}
	for _, d := range s.b.Eng.Devices() {
		live[d.Num] = d
	}
	for _, d := range set.Devices {
		info, ok := live[d.Num]
		st.Devices = append(st.Devices, DeviceView{Device: d, Running: ok, Error: s.b.DeviceError(d.Num),
			Armed: info.Armed, Playing: info.Playing, DoseUsed: info.DoseUsed})
	}
	for _, info := range s.b.Eng.Devices() {
		if !slices.ContainsFunc(set.Devices, func(d config.Device) bool { return d.Num == info.Num }) {
			st.Devices = append(st.Devices, DeviceView{
				Device: config.Device{Num: info.Num, Name: info.Name, Service: "mock", Comm: "test",
					CapShock: info.CapShock, CapVibrate: info.CapVibrate, DoseBudget: info.DoseBudget, Cooldown: info.CooldownRate},
				Running: true, Armed: info.Armed, Playing: info.Playing, DoseUsed: info.DoseUsed, Mock: true})
		}
	}
	for _, a := range set.Accounts {
		av := AccountView{Account: a}
		av.HasKey, av.KeyHint = s.b.HasSecret(a)
		for _, d := range set.Devices {
			if d.Account == a.ID {
				av.UsedBy = append(av.UsedBy, d.Name)
			}
		}
		st.Accounts = append(st.Accounts, av)
	}
	groups := s.b.Eng.Groups()
	for _, name := range engine.Sorted(groups) {
		st.Groups = append(st.Groups, GroupView{Name: name, Devices: groups[name]})
	}
	st.Library = s.b.Eng.Library()
	playing := s.b.Eng.PlayingSlots()
	for _, sl := range s.b.Eng.SaveSlots() {
		st.Slots = append(st.Slots, SlotView{SlotState: sl, Playing: playing[sl.Num]})
	}
	for _, c := range s.b.Srv.Clients() {
		st.Clients = append(st.Clients, ClientView{ID: c.ID, Name: c.Name, Description: c.Description, Addr: c.Addr, Since: c.Since.Format(time.Kitchen)})
	}
	st.Settings = SettingsView{Listen: s.b.Listen, Hotkey: set.StopAllHotkey, SettingsPath: s.b.Path}
	if s.shell != nil {
		st.Settings.StartAtLogin = s.shell.startAtLogin()
		st.Paused = s.shell.isPaused()
	}
	logs := s.b.Logs()
	if logsAfter >= 0 && logsAfter <= len(logs) {
		logs = logs[logsAfter:]
	}
	st.Logs = logs
	st.Version = s.b.Eng.Version
	return st
}

var deviceRef = regexp.MustCompile(`\bdevice D(\d+)\b`)

func (s *Service) exec(line string) error {
	r := s.b.Exec(line)
	if !strings.HasPrefix(r, "err ") {
		return nil
	}
	_, msg, _ := strings.Cut(strings.TrimPrefix(r, "err "), " ")
	// Name devices the way the window does.
	msg = deviceRef.ReplaceAllStringFunc(msg, func(m string) string {
		n, _ := strconv.Atoi(deviceRef.FindStringSubmatch(m)[1])
		for _, d := range s.b.Eng.Devices() {
			if d.Num == n {
				return d.Name
			}
		}
		return "device " + strconv.Itoa(n)
	})
	if strings.HasSuffix(msg, " is disarmed") {
		msg += ". Arm it on the Dashboard or Devices page."
	}
	return errors.New(msg)
}

// StopAll stops every device. Devices stay armed.
func (s *Service) StopAll() { s.b.Eng.StopAll() }

// PauseAll pauses or resumes all playback.
func (s *Service) PauseAll(pause bool) error {
	line := "PR"
	if pause {
		line = "PP"
	}
	if err := s.exec(line); err != nil {
		return err
	}
	if s.shell != nil {
		s.shell.setPaused(pause)
	}
	return nil
}

// ArmDevice arms or disarms a device.
func (s *Service) ArmDevice(num int, armed bool) error {
	return s.exec(fmt.Sprintf("DA D%d E%d", num, b2i(armed)))
}

// TestDevice sends a short vibrate (or beep) to a device.
func (s *Service) TestDevice(num int, beep bool) error { return s.b.Eng.Test(num, beep) }

// SaveDevice adds or updates a device.
func (s *Service) SaveDevice(d config.Device) error { return s.b.SaveDevice(d) }

// DeleteDevice removes a device.
func (s *Service) DeleteDevice(num int) error { return s.b.DeleteDevice(num) }

// SaveAccount adds or updates an account; an empty key keeps the stored one.
func (s *Service) SaveAccount(a config.Account, key string) error { return s.b.SaveAccount(a, key) }

// DeleteAccount removes an account no device uses.
func (s *Service) DeleteAccount(id string) error { return s.b.DeleteAccount(id) }

// SaveGroup creates or replaces a group.
func (s *Service) SaveGroup(name string, devices []int) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("enter a group name")
	}
	if err := s.b.Eng.SetGroup(name, devices); err != nil {
		return err
	}
	return s.b.Save()
}

// DeleteGroup removes a group.
func (s *Service) DeleteGroup(name string) error {
	s.b.Eng.DeleteGroup(name)
	return s.b.Save()
}

// SaveCue writes a cue to the library.
func (s *Service) SaveCue(c engine.LibraryCue) error {
	if strings.TrimSpace(c.ID) == "" {
		return errors.New("enter a cue ID")
	}
	if c.CycleMs <= 0 {
		c.CycleMs = 1000
	}
	return s.exec(fmt.Sprintf("CW C%s W%s X%s T%g L%d B%s", control.Quote(c.ID), control.Quote(c.Name),
		control.Quote(c.Description), c.CycleMs, c.Loops, control.Quote(c.Body)))
}

// DeleteCue removes a cue from the library. Slots keep their copy.
func (s *Service) DeleteCue(id string) error { return s.exec("CD C" + control.Quote(id)) }

// CheckCue parses a cue body and returns the error, or "" when it is valid.
func (s *Service) CheckCue(body string) string {
	if err := engine.ParseCue(body); err != nil {
		return err.Error()
	}
	return ""
}

// LoadIntoSlot loads a library cue into a slot.
func (s *Service) LoadIntoSlot(slot int, cueID string) error {
	return s.exec(fmt.Sprintf("SL S%d C%s", slot, control.Quote(cueID)))
}

// SaveSlot updates a slot's name, max, handling, loops, enabled state and target.
func (s *Service) SaveSlot(sl engine.SlotState) error {
	n := sl.Num
	for _, line := range []string{
		fmt.Sprintf("SN S%d W%s", n, control.Quote(sl.Name)),
		fmt.Sprintf("SM S%d V%d", n, sl.Max),
		fmt.Sprintf("SH S%d H%d", n, sl.Handling),
		fmt.Sprintf("SE S%d E%d", n, b2i(sl.Enabled)),
	} {
		if err := s.exec(line); err != nil {
			return err
		}
	}
	s.b.Eng.SetSlotLoops(n, sl.Loops)
	s.b.Eng.SetSlotTarget(n, sl.TargetDevices, sl.TargetGroup)
	return s.b.Save()
}

// SetSlotLocked locks a slot against changes from clients.
func (s *Service) SetSlotLocked(slot int, locked bool) error {
	s.b.Eng.SetLocked(slot, locked)
	return s.b.Save()
}

// RefreshSlot reloads a slot from the library.
func (s *Service) RefreshSlot(slot int) error { return s.exec(fmt.Sprintf("SR S%d", slot)) }

// ClearSlot empties a slot.
func (s *Service) ClearSlot(slot int) error { return s.exec(fmt.Sprintf("SC S%d", slot)) }

// TriggerSlot plays a slot on its device or group.
func (s *Service) TriggerSlot(slot int) error {
	for _, sl := range s.b.Eng.Slots() {
		if sl.Num == slot {
			line, err := sl.TriggerLine()
			if err != nil {
				return bridge.ErrNoTarget
			}
			return s.exec(line)
		}
	}
	return errors.New("this slot is empty")
}

// StopSlot stops a slot on every device.
func (s *Service) StopSlot(slot int) error { return s.exec(fmt.Sprintf("PS S%d", slot)) }

// SetAllSlotsEnabled enables or disables every slot.
func (s *Service) SetAllSlotsEnabled(enabled bool) error {
	for _, sl := range s.b.Eng.Slots() {
		if !sl.Locked {
			_ = s.exec(fmt.Sprintf("SE S%d E%d", sl.Num, b2i(enabled)))
		}
	}
	return nil
}

// Disconnect disconnects a client; 0 disconnects all.
func (s *Service) Disconnect(id int) {
	if id == 0 {
		s.b.Srv.KickAll()
		return
	}
	s.b.Srv.Kick(id)
}

// ExportCues saves the library to a file the user picks.
func (s *Service) ExportCues() error {
	if s.shell == nil {
		return errors.New("not available")
	}
	path, err := s.shell.saveDialog("cues.txt")
	if err != nil || path == "" {
		return err
	}
	return os.WriteFile(path, []byte(s.b.Eng.ExportCues()), 0o644)
}

// ImportCues adds cues from a file the user picks and returns how many.
func (s *Service) ImportCues() (int, error) {
	if s.shell == nil {
		return 0, errors.New("not available")
	}
	path, err := s.shell.openDialog()
	if err != nil || path == "" {
		return 0, err
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	n, err := s.b.Eng.ImportCues(string(text))
	_ = s.b.Save()
	return n, err
}

// SetStartAtLogin turns start at sign-in on or off.
func (s *Service) SetStartAtLogin(on bool) error {
	if s.shell == nil {
		return errors.New("not available")
	}
	return s.shell.setStartAtLogin(on)
}

// SetHotkey sets the global Stop all shortcut, for example "CmdOrCtrl+Shift+X".
// An empty string removes it.
func (s *Service) SetHotkey(keys string) error {
	if s.shell != nil {
		if err := s.shell.bindStopAll(keys); err != nil {
			return err
		}
	}
	return s.b.SetHotkey(keys)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
