//go:build !headless

package main

import (
	"flag"

	"github.com/atmega168/ShockBridge/internal/app"
	"github.com/atmega168/ShockBridge/internal/bridge"
)

func addGUIFlags(o *options) {
	flag.BoolVar(&o.headless, "headless", false, "run without a window or tray; serve the control API only")
}

func runGUI(b *bridge.Bridge, o options) error {
	return app.Run(b, app.Options{Minimized: o.minimized})
}
