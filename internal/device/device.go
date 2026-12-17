// Package device defines the driver interface every service and transport implements.
package device

import (
	"context"
	"time"
)

// Op is what a command does.
type Op uint8

const (
	Shock Op = iota + 1
	Vibrate
	Beep
	Stop
)

func (o Op) String() string {
	switch o {
	case Shock:
		return "shock"
	case Vibrate:
		return "vibrate"
	case Beep:
		return "beep"
	case Stop:
		return "stop"
	}
	return "unknown"
}

// Caps describes what a transport can do. The engine plans output from these,
// never from the service name.
type Caps struct {
	MinDuration time.Duration // shortest command; 0 = no limit
	MaxDuration time.Duration // longest command; 0 = no limit
	MinInterval time.Duration // finest step the transport can follow
	CanStop     bool          // a real stop, not just waiting the command out
	Replaces    bool          // a new command overwrites the running one
}

// Driver sends commands to one device.
type Driver interface {
	Caps() Caps
	// Send runs op at value (0-100 on the service scale) for d.
	Send(ctx context.Context, op Op, value int, d time.Duration) error
	// Stop ends whatever is running, where the transport allows it.
	Stop(ctx context.Context) error
	Close() error
}
