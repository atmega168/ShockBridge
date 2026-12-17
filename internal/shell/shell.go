// Package shell is the boundary between the bridge core and any GUI.
//
// The core implements Bridge; each GUI toolkit (Wails first, others later)
// implements Shell. The headless build uses Headless. Nothing in the core
// imports a GUI toolkit.
package shell

import (
	"context"

	"github.com/atmega168/ShockBridge/internal/engine"
	"github.com/atmega168/ShockBridge/internal/server"
)

// Bridge is everything a GUI may ask of the core.
type Bridge interface {
	// Exec runs one control API line with app (owner) rights and returns the reply.
	Exec(line string) string
	// Subscribe delivers event lines until the returned func is called.
	Subscribe(fn func(line string)) (unsubscribe func())
	Library() []engine.LibraryCue
	Slots() []engine.Slot
	SetSlotLocked(slot int, locked bool)
	Clients() []server.ClientInfo
	// Kick disconnects one client; id 0 disconnects all.
	Kick(id int)
	StopAll()
	SetSecret(entry, value string) error
}

// TrayState is shown by the tray icon.
type TrayState int

const (
	Idle TrayState = iota
	Armed
	Playing
	Stopped
)

// Autostart registers the app to start at login.
type Autostart interface {
	Enable() error
	Disable() error
	IsEnabled() (bool, error)
}

// Shell is implemented by each GUI toolkit.
type Shell interface {
	SetTrayState(TrayState)
	Notify(title, body string)
	Autostart() Autostart
	// SetHotkey binds a global hotkey (works without focus); empty keys unbinds.
	SetHotkey(name, keys string, fn func()) error
	// Run blocks until the user quits or ctx ends.
	Run(ctx context.Context, b Bridge) error
}

// Headless is a Shell with no window, tray or hotkeys.
type Headless struct{}

func (Headless) SetTrayState(TrayState)                 {}
func (Headless) Notify(string, string)                  {}
func (Headless) Autostart() Autostart                   { return nil }
func (Headless) SetHotkey(string, string, func()) error { return nil }
func (Headless) Run(ctx context.Context, _ Bridge) error {
	<-ctx.Done()
	return nil
}
