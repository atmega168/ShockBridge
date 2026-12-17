package engine

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atmega168/ShockBridge/internal/cue"
	"github.com/atmega168/ShockBridge/internal/device"
)

// Overflow is what happens when a play's worst-case dose does not fit.
type Overflow int

const (
	PlayUntilLimit Overflow = 0 // play; shock stops when the budget is spent
	Refuse         Overflow = 1 // refuse the play with E7
)

// LibraryCue is a saved cue.
type LibraryCue struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Body        string  `json:"body"`
	CycleMs     float64 `json:"cycle_ms"`
	Loops       int     `json:"loops"` // default loop count; 0 = repeat until stopped
}

// Source is where a slot's cue came from.
type Source string

const (
	FromLibrary Source = "library"
	FromAPI     Source = "api"
)

// Slot is a numbered place a cue is loaded into.
type Slot struct {
	Num      int
	Name     string
	Body     string
	CycleMs  float64
	Source   Source
	LibID    string
	Locked   bool // set in the app only
	Enabled  bool
	Max      int
	Handling Handling
	Loops    int // default loop count for PL; 0 = repeat until stopped

	// Where the app plays the slot when triggered from the GUI.
	TargetDevices []int
	TargetGroup   string

	parsed *cue.Cue
}

// Device is one output and its limits.
type Device struct {
	Num           int
	Name          string
	MinIntervalMs int
	MaxCueMs      int // 0 = no limit
	MaxShockMs    int // longest single shock event, 0 = no limit
	Caps          Caps
	Allowed       map[cue.Mode]bool
	Armed         bool

	driver device.Driver
	bucket *Bucket
	player *player
	mu     sync.Mutex // serialises driver calls
	busyTo time.Time  // when the last command sent ends
}

func (d *Device) send(ctx context.Context, op device.Op, value int, dur time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if end := time.Now().Add(dur); end.After(d.busyTo) {
		d.busyTo = end
	}
	return d.driver.Send(ctx, op, value, dur)
}

// stopOutput stops the device if a command it was sent may still be running.
func (d *Device) stopOutput() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.driver.Caps().CanStop && time.Now().Before(d.busyTo) {
		_ = d.driver.Stop(context.Background())
		d.busyTo = time.Time{}
	}
}

// DeviceConfig describes a device when it is added.
type DeviceConfig struct {
	Num           int
	Name          string
	Driver        device.Driver
	MinIntervalMs int
	MaxCueMs      int
	Caps          Caps
	DoseBudget    float64
	CooldownRate  float64
}

// Engine holds the cue library, slots, devices and groups, and plays cues.
// All methods are safe for concurrent use.
type Engine struct {
	mu       sync.Mutex
	library  map[string]*LibraryCue
	slots    map[int]*Slot
	devices  map[int]*Device
	groups   map[string][]int
	overflow Overflow
	global   float64 // global intensity %
	rate     float64 // global rate %
	verbose  int

	subsMu sync.Mutex
	subs   map[int]func(string)
	nextID int
	now    func() time.Time
	seed   int64

	Name, Version string
}

// New returns an empty engine.
func New() *Engine {
	return &Engine{
		library: map[string]*LibraryCue{},
		slots:   map[int]*Slot{},
		devices: map[int]*Device{},
		groups:  map[string][]int{},
		global:  100,
		rate:    100,
		subs:    map[int]func(string){},
		now:     time.Now,
		Name:    "ShockBridge",
		Version: version,
	}
}

// AddDevice registers a device. Devices start disarmed.
func (e *Engine) AddDevice(c DeviceConfig) *Device {
	d := &Device{
		Num: c.Num, Name: c.Name, MinIntervalMs: c.MinIntervalMs, MaxCueMs: c.MaxCueMs, Caps: c.Caps,
		Allowed: map[cue.Mode]bool{cue.Shock: true, cue.Vibrate: true, cue.Beep: true},
		driver:  c.Driver,
		bucket:  &Bucket{Budget: c.DoseBudget, Rate: c.CooldownRate},
	}
	if d.MinIntervalMs == 0 {
		d.MinIntervalMs = int(c.Driver.Caps().MinInterval / time.Millisecond)
	}
	d.MinIntervalMs = max(cue.GridMs, d.MinIntervalMs)
	d.player = newPlayer(e, d)
	e.mu.Lock()
	e.devices[d.Num] = d
	e.mu.Unlock()
	return d
}

// SetLocked locks or unlocks a slot. Locking is an app-only action.
func (e *Engine) SetLocked(slot int, locked bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.slot(slot)
	s.Locked = locked
}

// Subscribe registers fn for event lines; the returned func unsubscribes.
func (e *Engine) Subscribe(fn func(line string)) func() {
	e.subsMu.Lock()
	e.nextID++
	id := e.nextID
	e.subs[id] = fn
	e.subsMu.Unlock()
	return func() {
		e.subsMu.Lock()
		delete(e.subs, id)
		e.subsMu.Unlock()
	}
}

func (e *Engine) emit(line string) {
	e.subsMu.Lock()
	fns := make([]func(string), 0, len(e.subs))
	for _, fn := range e.subs {
		fns = append(fns, fn)
	}
	e.subsMu.Unlock()
	for _, fn := range fns {
		fn(line)
	}
}

// StopAll stops every device and flushes all queues. Devices stay armed.
func (e *Engine) StopAll() {
	e.mu.Lock()
	devs := e.deviceList()
	e.mu.Unlock()
	for _, d := range devs {
		d.player.stop()
	}
	e.emit("ev stopall")
}

// StopOwner stops every play started by one client. With timeout set, the
// stopped plays report "ev timeout" instead of "ev stop".
func (e *Engine) StopOwner(owner int, timeout bool) bool {
	e.mu.Lock()
	devs := e.deviceList()
	e.mu.Unlock()
	hit := false
	for _, d := range devs {
		if d.player.stopOwner(owner, timeout) {
			hit = true
		}
	}
	return hit
}

// Close stops all output and releases drivers.
func (e *Engine) Close() {
	e.StopAll()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, d := range e.devices {
		d.player.close()
		_ = d.driver.Close()
	}
}

func (e *Engine) deviceList() []*Device {
	out := make([]*Device, 0, len(e.devices))
	for _, d := range e.devices {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Num < out[j].Num })
	return out
}

func (e *Engine) slot(n int) *Slot {
	s, ok := e.slots[n]
	if !ok {
		s = &Slot{Num: n, Enabled: true, Max: 100, Loops: 1}
		e.slots[n] = s
	}
	return s
}

func evLine(kind string, pl *plan, dev int, extra string) string {
	s := fmt.Sprintf("ev %s S%d C%s D%d", kind, pl.slot, strconv.Quote(pl.cueName), dev)
	if extra != "" {
		s += " " + extra
	}
	return s
}

func quoteKV(s string) string { return strconv.Quote(s) }

// fmtKV formats key:value pairs; floats get one decimal.
func fmtKV(kv ...any) string {
	var b []string
	for i := 0; i+1 < len(kv); i += 2 {
		var v string
		switch x := kv[i+1].(type) {
		case float64:
			v = strconv.FormatFloat(math.Round(x*10)/10, 'f', 1, 64)
		case string:
			v = x
		default:
			v = fmt.Sprint(x)
		}
		b = append(b, fmt.Sprintf("%v:%s", kv[i], v))
	}
	return strings.Join(b, " ")
}

// SetGroup creates or replaces a group of existing devices.
func (e *Engine) SetGroup(name string, nums []int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, n := range nums {
		if _, ok := e.devices[n]; !ok {
			return fmt.Errorf("group %q: device %d not found", name, n)
		}
	}
	e.groups[name] = append([]int(nil), nums...)
	return nil
}

// version is set at build time with -ldflags "-X .../internal/engine.version=1.2.3".
var version = "0.1.0"
