// Package mock is an in-memory device that records every command, for tests,
// dry runs and the headless build's demo mode.
package mock

import (
	"context"
	"sync"
	"time"

	"github.com/atmega168/ShockBridge/internal/device"
)

// Call is one recorded command.
type Call struct {
	At       time.Time
	Op       device.Op
	Value    int
	Duration time.Duration
}

// Driver records commands. It is safe for concurrent use.
type Driver struct {
	caps  device.Caps
	mu    sync.Mutex
	calls []Call
	now   func() time.Time
}

// New returns a mock with the given caps.
func New(caps device.Caps) *Driver { return &Driver{caps: caps, now: time.Now} }

func (d *Driver) Caps() device.Caps { return d.caps }

func (d *Driver) Send(_ context.Context, op device.Op, value int, dur time.Duration) error {
	d.record(Call{At: d.now(), Op: op, Value: value, Duration: dur})
	return nil
}

func (d *Driver) Stop(context.Context) error {
	d.record(Call{At: d.now(), Op: device.Stop})
	return nil
}

func (d *Driver) Close() error { return nil }

func (d *Driver) record(c Call) {
	d.mu.Lock()
	d.calls = append(d.calls, c)
	d.mu.Unlock()
}

// Calls returns a copy of the recorded commands.
func (d *Driver) Calls() []Call {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Call(nil), d.calls...)
}
