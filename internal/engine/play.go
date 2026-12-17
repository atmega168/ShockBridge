package engine

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/atmega168/ShockBridge/internal/control"
	"github.com/atmega168/ShockBridge/internal/cue"
)

// devicePlan is the rendered output for one device of one play request.
type devicePlan struct {
	dev      *Device
	segs     []Segment // first loop, for dry runs
	notes    []Note    // first loop
	worst    float64   // worst-case shock dose over all loops (one period for L0 without DL)
	loops    int       // 0 = repeat until stopped
	periodMs int
	maxMs    int                        // device max cue length, 0 = none
	render   func() ([]Segment, []Note) // one period with fresh random rolls
}

// playRequest is a resolved PL, PV or PD.
type playRequest struct {
	slot     *Slot
	plans    []*devicePlan
	overlap  int
	priority int
}

// mapChannels assigns cue channels to device sets. The caller holds e.mu.
func (e *Engine) mapChannels(c *control.Command, cu *cue.Cue) (map[string][]*Device, *cerr) {
	out := map[string][]*Device{}
	if a, ok, err := str(c, 'A'); err != nil {
		return nil, err
	} else if ok {
		if !cu.Named() {
			return nil, fail(control.EChannel, "cue has no channels to assign")
		}
		names := map[string]bool{}
		for _, ch := range cu.Channels {
			names[ch.Name] = true
		}
		for _, pair := range strings.Fields(a) {
			name, target, found := strings.Cut(pair, "=")
			if !found || target == "" {
				return nil, fail(control.EBadWord, "A entries look like a=D1 or b=Gname")
			}
			if !names[name] {
				return nil, fail(control.EChannel, "channel %s not in the cue", name)
			}
			if _, dup := out[name]; dup {
				return nil, fail(control.EChannel, "channel %s mapped twice", name)
			}
			var set []*Device
			switch target[0] {
			case 'D', 'd':
				for _, part := range strings.Split(target[1:], ",") {
					n, err := strconv.Atoi(part)
					d, ok := e.devices[n]
					if err != nil || !ok {
						return nil, fail(control.EDeviceUnknown, "device not found D%s", part)
					}
					set = append(set, d)
				}
			case 'G', 'g':
				g, err := e.group(strings.Trim(target[1:], `"`))
				if err != nil {
					return nil, err
				}
				set = g
			default:
				return nil, fail(control.EBadWord, "A entries look like a=D1 or b=Gname")
			}
			out[name] = set
		}
		return out, nil
	}
	sets, err := e.targets(c)
	if err != nil {
		return nil, err
	}
	if len(sets) == 0 {
		return nil, fail(control.EBadWord, "%s needs D, G or A", c.Code)
	}
	if !cu.Named() {
		out[""] = flatten(sets)
		return out, nil
	}
	// Channels map in order onto the targets; extras on either side are skipped.
	for i, ch := range cu.Channels {
		if i < len(sets) {
			out[ch.Name] = sets[i]
		}
	}
	return out, nil
}

// resolvePlay builds per-device plans. The caller holds e.mu.
func (e *Engine) resolvePlay(c *control.Command) (*playRequest, *cerr) {
	n, ok, err := intWord(c, 'S', 1, 9999)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fail(control.EBadWord, "%s needs S", c.Code)
	}
	s, found := e.slots[n]
	if !found || s.parsed == nil || s.Body == "" {
		return nil, fail(control.ESlotEmpty, "slot S%d is empty", n)
	}
	if !s.Enabled {
		return nil, fail(control.ESlotEmpty, "slot S%d is disabled", n)
	}
	loops, err := loopsWord(c, s.Loops)
	if err != nil {
		return nil, err
	}
	rate, hasRate, err := num(c, 'R', 0.01, 100)
	if err != nil {
		return nil, err
	}
	if !hasRate {
		rate = 1
	}
	intensity, hasI, err := num(c, 'I', 0, 100)
	if err != nil {
		return nil, err
	}
	if !hasI {
		intensity = 100
	}
	overlap, _, err := intWord(c, 'O', 0, 3)
	if err != nil {
		return nil, err
	}
	prio, hasK, err := intWord(c, 'K', 0, 9)
	if err != nil {
		return nil, err
	}
	if !hasK {
		prio = 5
	}
	mapping, merr := e.mapChannels(c, s.parsed)
	if merr != nil {
		return nil, merr
	}

	cycleMs := s.CycleMs / rate / (e.rate / 100)
	per, _ := s.parsed.Period()
	periodMs := float64(per) * cycleMs
	lv := Levels{SlotMax: s.Max, Handling: s.Handling, CuePeak: s.parsed.Peak(), Intensity: intensity, Global: e.global}

	// Collect each device's channels, in device order.
	byDev := map[int][]string{}
	var order []*Device
	for _, ch := range s.parsed.Channels {
		for _, d := range mapping[ch.Name] {
			if _, seen := byDev[d.Num]; !seen {
				order = append(order, d)
			}
			byDev[d.Num] = append(byDev[d.Num], ch.Name)
		}
	}
	if len(order) == 0 {
		return nil, fail(control.EChannel, "no channel maps to a device")
	}
	req := &playRequest{slot: s, overlap: overlap, priority: prio}
	for _, d := range order {
		if !d.Armed {
			return nil, fail(control.EDisarmed, "device D%d is disarmed", d.Num)
		}
		if loops > 0 && d.MaxCueMs > 0 && periodMs*float64(loops) > float64(d.MaxCueMs) {
			return nil, fail(control.ETooLong, "cue length %.0f ms is over D%d max %d ms", periodMs*float64(loops), d.Num, d.MaxCueMs)
		}
		wantCh := map[string]bool{}
		for _, ch := range byDev[d.Num] {
			wantCh[ch] = true
		}
		renderOne := func(worst bool) ([]Segment, []Note) {
			e.seed++
			evs, _ := s.parsed.Compile(cue.Options{CycleMs: cycleMs, Loops: 1, Worst: worst, Seed: e.seed})
			var mine []cue.Event
			for _, ev := range evs {
				if wantCh[ev.Channel] && d.Allowed[ev.Mode] {
					mine = append(mine, ev)
				}
			}
			segs, notes := Render(mine, d.MinIntervalMs, lv, d.Caps)
			if d.MaxShockMs > 0 {
				segs = capShock(segs, d.MaxShockMs)
			}
			return segs, notes
		}
		dp := &devicePlan{dev: d, loops: loops, periodMs: int(math.Round(periodMs)), maxMs: d.MaxCueMs}
		dp.render = func() ([]Segment, []Note) {
			e.mu.Lock() // seed counter
			defer e.mu.Unlock()
			return renderOne(false)
		}
		worstSegs, _ := renderOne(true)
		n := loops
		if n == 0 {
			n = 1
			if d.MaxCueMs > 0 {
				n = max(1, int(math.Ceil(float64(d.MaxCueMs)/periodMs)))
			}
		}
		dp.worst = TotalDose(worstSegs) * float64(n)
		dp.segs, dp.notes = renderOne(false)
		req.plans = append(req.plans, dp)
	}
	return req, nil
}

// capShock shortens shock segments longer than maxMs.
func capShock(segs []Segment, maxMs int) []Segment {
	for i := range segs {
		if segs[i].Mode == cue.Shock && segs[i].EndMs-segs[i].StartMs > maxMs {
			segs[i].EndMs = segs[i].StartMs + maxMs/cue.GridMs*cue.GridMs
		}
	}
	return segs
}

func (e *Engine) execPlay(c *control.Command, owner int) ([]string, *cerr) {
	switch c.Code {
	case "PP", "PR", "PS":
		return e.execTransport(c)
	}
	e.mu.Lock()
	req, err := e.resolvePlay(c)
	if err != nil {
		e.mu.Unlock()
		return nil, err
	}
	now := e.now()
	switch c.Code {
	case "PV":
		defer e.mu.Unlock()
		var out []string
		for _, dp := range req.plans {
			free := dp.dev.bucket.Free(now)
			fits := "1"
			if dp.worst > free+1e-9 {
				fits = "0"
			}
			if len(req.plans) > 1 {
				out = append(out, fmt.Sprintf("D%d", dp.dev.Num))
			}
			out = append(out, fmtKV("dose", dp.worst, "free", free, "fits", fits))
		}
		return out, nil
	case "PD":
		defer e.mu.Unlock()
		var out []string
		for _, dp := range req.plans {
			out = append(out, fmt.Sprintf("D%d", dp.dev.Num))
			for _, s := range dp.segs {
				out = append(out, fmt.Sprintf("%c%d@%d-%d", s.Mode, s.Value, s.StartMs, s.EndMs))
			}
			for _, n := range dp.notes {
				out = append(out, fmt.Sprintf("%s@%d", n.Kind, n.AtMs))
			}
		}
		return out, nil
	}
	// PL
	if e.overflow == Refuse {
		for _, dp := range req.plans {
			if free := dp.dev.bucket.Free(now); dp.worst > free+1e-9 {
				e.mu.Unlock()
				return nil, fail(control.EDose, "dose budget exceeded D%d need:%.1f free:%.1f", dp.dev.Num, dp.worst, free)
			}
		}
	}
	for _, dp := range req.plans {
		if busy := dp.dev.player.busy(); busy >= 0 && req.priority <= busy && req.overlap == 3 {
			e.mu.Unlock()
			return nil, fail(control.EIgnored, "D%d is busy", dp.dev.Num)
		}
		if busy := dp.dev.player.busy(); busy > req.priority {
			e.mu.Unlock()
			return nil, fail(control.EIgnored, "D%d is playing a higher priority cue", dp.dev.Num)
		}
	}
	if req.overlap == 2 {
		e.mu.Unlock()
		return nil, fail(control.EBadWord, "O2 layer is not implemented yet")
	}
	verbose := e.verbose
	name := req.slot.LibID
	if name == "" {
		name = req.slot.Name
	}
	e.mu.Unlock()
	for _, dp := range req.plans {
		pl := &plan{slot: req.slot.Num, cueName: name, priority: req.priority, owner: owner,
			first: dp.segs, render: dp.render, loops: dp.loops, periodMs: dp.periodMs, maxMs: dp.maxMs}
		if verbose >= 1 {
			for _, n := range dp.notes {
				e.emit(noteLine(pl, dp.dev.Num, n))
			}
		}
		busy := dp.dev.player.busy()
		if req.overlap == 1 && busy >= 0 && req.priority <= busy {
			dp.dev.player.enqueue(pl)
		} else {
			dp.dev.player.replace(pl)
		}
	}
	return nil, nil
}

func noteLine(pl *plan, dev int, n Note) string {
	if n.Kind == "drop" {
		return evLine("drop", pl, dev, fmtKV("at", n.AtMs, "len", n.LenMs, "reason", n.Reason))
	}
	return evLine("clamp", pl, dev, fmtKV("at", n.AtMs, "level", n.Level, "to", n.To, "reason", n.Reason))
}

// execTransport handles pause, resume and stop.
func (e *Engine) execTransport(c *control.Command) ([]string, *cerr) {
	e.mu.Lock()
	sets, err := e.targets(c)
	if err != nil {
		e.mu.Unlock()
		return nil, err
	}
	devs := flatten(sets)
	if len(devs) == 0 {
		devs = e.deviceList()
	}
	slot, hasSlot, err := intWord(c, 'S', 1, 9999)
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	for _, d := range devs {
		switch c.Code {
		case "PP", "PR":
			d.player.setPaused(c.Code == "PP", slot)
		case "PS":
			if hasSlot {
				d.player.stopSlot(slot)
			} else {
				d.player.stop()
			}
		}
	}
	return nil, nil
}
