//go:build headless

package main

import "github.com/atmega168/ShockBridge/internal/bridge"

// This build has no GUI; it always runs headless.
func addGUIFlags(o *options) { o.headless = true }

func runGUI(*bridge.Bridge, options) error { return nil }
