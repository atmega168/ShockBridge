package engine

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/atmega168/ShockBridge/internal/control"
)

// DeviceInfo is a snapshot of one device for display.
type DeviceInfo struct {
	Num           int     `json:"num"`
	Name          string  `json:"name"`
	Armed         bool    `json:"armed"`
	Playing       bool    `json:"playing"`
	DoseUsed      float64 `json:"doseUsed"`
	DoseBudget    float64 `json:"doseBudget"`
	CooldownRate  float64 `json:"cooldownRate"`
	CapShock      int     `json:"capShock"`
	CapVibrate    int     `json:"capVibrate"`
	MinIntervalMs int     `json:"minIntervalMs"`
	MaxCueMs      int     `json:"maxCueMs"`
}

// Devices returns a snapshot of all devices, by number.
func (e *Engine) Devices() []DeviceInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	var out []DeviceInfo
	for _, d := range e.deviceList() {
		out = append(out, DeviceInfo{
			Num: d.Num, Name: d.Name, Armed: d.Armed, Playing: d.player.busy() >= 0,
			DoseUsed: d.bucket.Used(now), DoseBudget: d.bucket.Budget, CooldownRate: d.bucket.Rate,
			CapShock: d.Caps.Shock, CapVibrate: d.Caps.Vibrate, MinIntervalMs: d.MinIntervalMs, MaxCueMs: d.MaxCueMs,
		})
	}
	return out
}

// RemoveDevice stops a device, closes its driver and removes it from groups.
func (e *Engine) RemoveDevice(num int) {
	e.mu.Lock()
	d, ok := e.devices[num]
	if ok {
		delete(e.devices, num)
		for g, nums := range e.groups {
			kept := nums[:0]
			for _, n := range nums {
				if n != num {
					kept = append(kept, n)
				}
			}
			e.groups[g] = kept
		}
	}
	e.mu.Unlock()
	if ok {
		d.player.stop()
		d.player.close()
		_ = d.driver.Close()
	}
}

// Groups returns all groups by name.
func (e *Engine) Groups() map[string][]int {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(map[string][]int, len(e.groups))
	for k, v := range e.groups {
		out[k] = append([]int(nil), v...)
	}
	return out
}

// DeleteGroup removes a group.
func (e *Engine) DeleteGroup(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.groups, name)
}

// SetSlotTarget stores which devices or group the app plays a slot on.
func (e *Engine) SetSlotTarget(slot int, devices []int, group string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.slot(slot)
	s.TargetDevices = append([]int(nil), devices...)
	s.TargetGroup = group
}

// TriggerLine is the play line for a slot's stored target.
func (s Slot) TriggerLine() (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "PL S%d", s.Num)
	if len(s.TargetDevices) > 0 {
		parts := make([]string, len(s.TargetDevices))
		for i, n := range s.TargetDevices {
			parts[i] = strconv.Itoa(n)
		}
		b.WriteString(" D" + strings.Join(parts, ","))
	}
	if s.TargetGroup != "" {
		b.WriteString(" G" + control.Quote(s.TargetGroup))
	}
	if len(s.TargetDevices) == 0 && s.TargetGroup == "" {
		return "", fmt.Errorf("slot %d has no device or group", s.Num)
	}
	return b.String(), nil
}

// ExportCues writes the library as cue file text: one CW line per cue.
func (e *Engine) ExportCues() string {
	var b strings.Builder
	for _, c := range e.Library() {
		fmt.Fprintf(&b, "CW C%s W%s X%s T%g L%d B%s\n", control.Quote(c.ID), control.Quote(c.Name),
			control.Quote(c.Description), c.CycleMs, c.Loops, control.Quote(c.Body))
	}
	return b.String()
}

// ImportCues reads cue file text. Lines other than CW are refused.
func (e *Engine) ImportCues(text string) (int, error) {
	n := 0
	for i, line := range control.SplitLines(text) {
		c, err := control.Parse(line)
		if err != nil {
			return n, fmt.Errorf("line %d: %v", i+1, err)
		}
		if c == nil {
			continue
		}
		if c.Code != "CW" {
			return n, fmt.Errorf("line %d: only cue lines are allowed", i+1)
		}
		if _, cerr := e.Exec(c); cerr != nil {
			return n, fmt.Errorf("line %d: %v", i+1, cerr)
		}
		n++
	}
	return n, nil
}

// SlotState is the saved form of a slot.
type SlotState struct {
	Num           int      `json:"num"`
	Name          string   `json:"name,omitempty"`
	Body          string   `json:"body"`
	CycleMs       float64  `json:"cycle_ms"`
	Source        Source   `json:"source"`
	LibID         string   `json:"cue,omitempty"`
	Locked        bool     `json:"locked,omitempty"`
	Enabled       bool     `json:"enabled"`
	Max           int      `json:"max"`
	Handling      Handling `json:"handling"`
	Loops         int      `json:"loops"`
	TargetDevices []int    `json:"devices,omitempty"`
	TargetGroup   string   `json:"group,omitempty"`
}

// SaveSlots returns all non-empty slots for saving.
func (e *Engine) SaveSlots() []SlotState {
	var out []SlotState
	for _, s := range e.Slots() {
		out = append(out, SlotState{s.Num, s.Name, s.Body, s.CycleMs, s.Source, s.LibID, s.Locked, s.Enabled,
			s.Max, s.Handling, s.Loops, s.TargetDevices, s.TargetGroup})
	}
	return out
}

// RestoreSlots loads saved slots; slots whose body no longer parses are skipped.
func (e *Engine) RestoreSlots(states []SlotState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, st := range states {
		parsed, err := parseBody(st.Body)
		if err != nil && st.Body != "" {
			continue
		}
		s := e.slot(st.Num)
		*s = Slot{Num: st.Num, Name: st.Name, Body: st.Body, CycleMs: st.CycleMs, Source: st.Source, LibID: st.LibID,
			Locked: st.Locked, Enabled: st.Enabled, Max: st.Max, Handling: st.Handling, Loops: st.Loops,
			TargetDevices: st.TargetDevices, TargetGroup: st.TargetGroup, parsed: parsed}
	}
}

// Sorted returns map keys in order; a small helper for callers.
func Sorted(m map[string][]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Test sends a short vibrate or beep to a device, armed or not, so the user
// can check the connection. Shock is never sent by a test.
func (e *Engine) Test(num int, beep bool) error {
	e.mu.Lock()
	d, ok := e.devices[num]
	e.mu.Unlock()
	if !ok {
		return fmt.Errorf("device %d is not running", num)
	}
	op, val := opOf('V'), min(d.Caps.Vibrate, 30)
	if beep {
		op, val = opOf('B'), 100
	}
	dur := 500 * time.Millisecond
	if min := d.driver.Caps().MinDuration; dur < min {
		dur = min
	}
	return d.send(context.Background(), op, val, dur)
}

// ParseCue checks a cue body and returns the parse error, if any.
func ParseCue(body string) error {
	if _, err := parseBody(body); err != nil {
		return fmt.Errorf("%s", err.Msg)
	}
	return nil
}

// SetSlotLoops sets a slot's default loop count (0 = repeat until stopped).
func (e *Engine) SetSlotLoops(slot, loops int) {
	if loops < 0 {
		loops = 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.slot(slot).Loops = loops
}

// PlayingSlots returns the slots that are playing on at least one device.
func (e *Engine) PlayingSlots() map[int]bool {
	e.mu.Lock()
	devs := e.deviceList()
	e.mu.Unlock()
	out := map[int]bool{}
	for _, d := range devs {
		d.player.mu.Lock()
		if d.player.current != nil {
			out[d.player.current.slot] = true
		}
		d.player.mu.Unlock()
	}
	return out
}
