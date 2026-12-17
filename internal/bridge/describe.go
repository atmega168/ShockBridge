package bridge

import (
	"fmt"
	"strings"

	"github.com/atmega168/ShockBridge/internal/control"
)

// describe turns an event line into plain words for the activity log.
func describe(line string, name func(int) string) string {
	rest, ok := strings.CutPrefix(line, "ev ")
	if !ok {
		return ""
	}
	kind, args, _ := strings.Cut(rest, " ")
	words := args
	// Keep only the letter words; key:value data follows them.
	if i := strings.Index(words, ":"); i >= 0 {
		if j := strings.LastIndex(words[:i], " "); j >= 0 {
			words = words[:j]
		}
	}
	c, err := control.Parse("EV " + words)
	if err != nil || c == nil {
		return line
	}
	slot := ""
	if v, ok := c.Words['S']; ok {
		slot = fmt.Sprintf("Slot %g", v.Num)
		if name := c.Words['C'].Str; name != "" {
			slot += " · " + name
		}
	}
	dev := ""
	if v, ok := c.Words['D']; ok {
		dev = " on " + name(int(v.Num))
	}
	switch kind {
	case "start":
		return slot + " started" + dev
	case "end":
		return slot + " finished" + dev
	case "stop":
		return slot + " stopped" + dev
	case "pause":
		return slot + " paused" + dev
	case "resume":
		return slot + " resumed" + dev
	case "timeout":
		return slot + " stopped" + dev + ": the client went quiet"
	case "stopall":
		return "Stop all"
	case "dose":
		return slot + dev + ": dose budget reached, shock skipped"
	case "drop":
		return slot + dev + ": a step was too short for this device and was skipped"
	case "clamp":
		return slot + dev + ": a level was lowered to the slot maximum"
	case "error":
		if _, msg, ok := strings.Cut(args, "msg:"); ok {
			return slot + dev + ": " + strings.Trim(msg, `"`)
		}
		return slot + dev + ": device error"
	case "kicked":
		return ""
	}
	return line
}
