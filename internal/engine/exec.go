package engine

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/atmega168/ShockBridge/internal/control"
	"github.com/atmega168/ShockBridge/internal/cue"
)

type cerr = control.Error

func fail(code int, format string, args ...any) *cerr {
	return &cerr{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// allowed lists the word letters each code accepts (N is always allowed).
var allowed = map[string]string{
	"PL": "SDGALRIOK", "PV": "SDGALRIOK", "PD": "SDGALRIOK",
	"PP": "SDG", "PR": "SDG", "PS": "SDG", "XX": "",
	"CW": "CBTWXL", "CN": "CWX", "CC": "C", "CD": "C", "CL": "C",
	"SL": "SCWVH", "SR": "S", "SW": "SBTWL", "SN": "SW", "SM": "SV", "SH": "SH",
	"SE": "SE", "SC": "S", "SI": "S",
	"DI": "DGV", "DL": "DGV", "DB": "DGV", "DR": "DGV", "DC": "DGMV", "DE": "DGV",
	"DO": "DGME", "DA": "DGE", "DQ": "DG",
	"GS": "GD", "GD": "G", "GL": "G",
	"BO": "V", "BV": "V", "BR": "V", "BI": "V",
}

// Exec runs one parsed command for the app (owner 0) and returns its reply
// data (key:value pairs) or an error.
func (e *Engine) Exec(c *control.Command) ([]string, *cerr) { return e.ExecAs(c, 0) }

// ExecAs runs a command for a client; plays it starts belong to that client.
// Session commands (BH, BK, BW) are handled by the server.
func (e *Engine) ExecAs(c *control.Command, owner int) ([]string, *cerr) {
	letters, ok := allowed[c.Code]
	if !ok {
		return nil, fail(control.EUnknownCode, "unknown code %s", c.Code)
	}
	for l := range c.Words {
		if !strings.ContainsRune(letters, rune(l)) {
			return nil, fail(control.EBadWord, "%c not used by %s", l, c.Code)
		}
	}
	if c.Code == "XX" {
		e.StopAll()
		return nil, nil
	}
	switch c.Code[0] {
	case 'P':
		return e.execPlay(c, owner)
	case 'C':
		return e.execCue(c)
	case 'S':
		return e.execSlot(c)
	case 'D':
		return e.execDevice(c)
	case 'G':
		return e.execGroup(c)
	case 'B':
		return e.execBridge(c)
	}
	return nil, fail(control.EUnknownCode, "unknown code %s", c.Code)
}

// --- word helpers ---

func str(c *control.Command, l byte) (string, bool, *cerr) {
	v, ok := c.Words[l]
	if !ok {
		return "", false, nil
	}
	if v.Kind != control.KindString {
		return "", true, fail(control.EBadWord, "%c must be a quoted string", l)
	}
	return v.Str, true, nil
}

func num(c *control.Command, l byte, lo, hi float64) (float64, bool, *cerr) {
	v, ok := c.Words[l]
	if !ok {
		return 0, false, nil
	}
	if v.Kind != control.KindNumber || v.Num < lo || v.Num > hi {
		return 0, true, fail(control.EBadWord, "%c must be a number %g to %g", l, lo, hi)
	}
	return v.Num, true, nil
}

func intWord(c *control.Command, l byte, lo, hi int) (int, bool, *cerr) {
	f, ok, err := num(c, l, float64(lo), float64(hi))
	if err != nil || !ok {
		return 0, ok, err
	}
	if f != math.Trunc(f) {
		return 0, true, fail(control.EBadWord, "%c must be a whole number", l)
	}
	return int(f), true, nil
}

func need(c *control.Command, letters string) *cerr {
	for _, l := range []byte(letters) {
		if !c.Has(l) {
			return fail(control.EBadWord, "%s needs %c", c.Code, l)
		}
	}
	return nil
}

// targets resolves D and G words into device sets, in the order given.
// The caller holds e.mu.
func (e *Engine) targets(c *control.Command) ([][]*Device, *cerr) {
	var out [][]*Device
	if v, ok := c.Words['D']; ok {
		if v.Kind != control.KindNumber && v.Kind != control.KindList {
			return nil, fail(control.EBadWord, "D must be a device number or list")
		}
		for _, f := range v.List {
			d, ok := e.devices[int(f)]
			if !ok || f != math.Trunc(f) {
				return nil, fail(control.EDeviceUnknown, "device not found D%g", f)
			}
			out = append(out, []*Device{d})
		}
	}
	if g, ok, err := str(c, 'G'); err != nil {
		return nil, err
	} else if ok {
		set, err := e.group(g)
		if err != nil {
			return nil, err
		}
		out = append(out, set)
	}
	return out, nil
}

func (e *Engine) group(name string) ([]*Device, *cerr) {
	nums, ok := e.groups[name]
	if !ok {
		return nil, fail(control.EDeviceUnknown, "group not found G%s", strconv.Quote(name))
	}
	set := make([]*Device, 0, len(nums))
	for _, n := range nums {
		if d, ok := e.devices[n]; ok {
			set = append(set, d)
		}
	}
	return set, nil
}

func flatten(sets [][]*Device) []*Device {
	seen := map[int]bool{}
	var out []*Device
	for _, s := range sets {
		for _, d := range s {
			if !seen[d.Num] {
				seen[d.Num] = true
				out = append(out, d)
			}
		}
	}
	return out
}

// --- cues ---

func parseBody(body string) (*cue.Cue, *cerr) {
	c, err := cue.Parse(body)
	if err != nil {
		return nil, fail(control.ECueParse, "%v", err)
	}
	if _, err := c.Period(); err != nil {
		return nil, fail(control.ECueParse, "%v", err)
	}
	return c, nil
}

func cycleWord(c *control.Command) (float64, *cerr) {
	t, ok, err := num(c, 'T', cue.GridMs, 600000)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 1000, nil
	}
	return t, nil
}

// loopsWord reads L (0 = repeat until stopped); def when absent.
func loopsWord(c *control.Command, def int) (int, *cerr) {
	l, ok, err := intWord(c, 'L', 0, 10000)
	if err != nil {
		return 0, err
	}
	if !ok {
		return def, nil
	}
	return l, nil
}

func (e *Engine) execCue(c *control.Command) ([]string, *cerr) {
	e.mu.Lock()
	defer e.mu.Unlock()
	id, hasID, err := str(c, 'C')
	if err != nil {
		return nil, err
	}
	if c.Code == "CL" {
		if !hasID {
			ids := make([]string, 0, len(e.library))
			for k := range e.library {
				ids = append(ids, k)
			}
			sort.Strings(ids)
			out := []string{fmt.Sprintf("count:%d", len(ids))}
			for _, k := range ids {
				out = append(out, "C"+strconv.Quote(k))
			}
			return out, nil
		}
		lc, ok := e.library[id]
		if !ok {
			return nil, fail(control.ECueNotFound, "cue not found C%s", strconv.Quote(id))
		}
		return []string{"C" + strconv.Quote(lc.ID), "W" + strconv.Quote(lc.Name), "X" + strconv.Quote(lc.Description),
			fmt.Sprintf("T%g", lc.CycleMs), fmt.Sprintf("L%d", lc.Loops), "B" + strconv.Quote(lc.Body)}, nil
	}
	if !hasID || id == "" {
		return nil, fail(control.EBadWord, "%s needs C", c.Code)
	}
	switch c.Code {
	case "CW":
		if err := need(c, "B"); err != nil {
			return nil, err
		}
		body, _, err := str(c, 'B')
		if err != nil {
			return nil, err
		}
		parsed, perr := parseBody(body)
		if perr != nil {
			return nil, perr
		}
		cyc, err := cycleWord(c)
		if err != nil {
			return nil, err
		}
		lc := e.library[id]
		if lc == nil {
			lc = &LibraryCue{ID: id, Loops: 1}
			e.library[id] = lc
		}
		loops, err := loopsWord(c, lc.Loops)
		if err != nil {
			return nil, err
		}
		lc.Body, lc.CycleMs, lc.Loops = body, cyc, loops
		if w, ok, err := str(c, 'W'); err != nil {
			return nil, err
		} else if ok {
			lc.Name = w
		}
		if x, ok, err := str(c, 'X'); err != nil {
			return nil, err
		} else if ok {
			lc.Description = x
		}
		per, _ := parsed.Period()
		return []string{fmt.Sprintf("period:%d", per)}, nil
	}
	lc, ok := e.library[id]
	if !ok {
		return nil, fail(control.ECueNotFound, "cue not found C%s", strconv.Quote(id))
	}
	switch c.Code {
	case "CN":
		if !c.Has('W') && !c.Has('X') {
			return nil, fail(control.EBadWord, "CN needs W or X")
		}
		if w, ok, err := str(c, 'W'); err != nil {
			return nil, err
		} else if ok {
			lc.Name = w
		}
		if x, ok, err := str(c, 'X'); err != nil {
			return nil, err
		} else if ok {
			lc.Description = x
		}
	case "CC":
		lc.Body = ""
	case "CD":
		delete(e.library, id)
	}
	return nil, nil
}

// Library returns a copy of the cue library, sorted by ID.
func (e *Engine) Library() []LibraryCue {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]LibraryCue, 0, len(e.library))
	for _, lc := range e.library {
		out = append(out, *lc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// --- slots ---

func (e *Engine) execSlot(c *control.Command) ([]string, *cerr) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c.Code == "SI" {
		if n, ok, err := intWord(c, 'S', 1, 9999); err != nil {
			return nil, err
		} else if ok {
			return slotInfo(e.slot(n)), nil
		}
		nums := make([]int, 0, len(e.slots))
		for n, s := range e.slots {
			if s.Body != "" {
				nums = append(nums, n)
			}
		}
		sort.Ints(nums)
		out := []string{fmt.Sprintf("count:%d", len(nums))}
		for _, n := range nums {
			out = append(out, fmt.Sprintf("S%d", n))
		}
		return out, nil
	}
	n, ok, err := intWord(c, 'S', 1, 9999)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fail(control.EBadWord, "%s needs S", c.Code)
	}
	s := e.slot(n)
	if s.Locked {
		return nil, fail(control.ESlotLocked, "slot S%d is locked", n)
	}
	switch c.Code {
	case "SL":
		id, ok, err := str(c, 'C')
		if err != nil || !ok {
			return nil, firstErr(err, fail(control.EBadWord, "SL needs C"))
		}
		lc, found := e.library[id]
		if !found {
			return nil, fail(control.ECueNotFound, "cue not found C%s", strconv.Quote(id))
		}
		parsed, perr := parseBody(lc.Body)
		if perr != nil {
			return nil, perr
		}
		max, hasMax, err := intWord(c, 'V', 0, 100)
		if err != nil {
			return nil, err
		}
		h, hasH, err := intWord(c, 'H', 0, 1)
		if err != nil {
			return nil, err
		}
		s.Body, s.CycleMs, s.Source, s.LibID, s.parsed, s.Loops = lc.Body, lc.CycleMs, FromLibrary, lc.ID, parsed, lc.Loops
		s.Name = lc.Name
		if w, ok, err := str(c, 'W'); err != nil {
			return nil, err
		} else if ok {
			s.Name = w
		}
		if hasMax {
			s.Max = max
		}
		if hasH {
			s.Handling = Handling(h)
		}
	case "SR":
		if s.Source != FromLibrary {
			return nil, fail(control.ENoRefresh, "slot S%d was not loaded from the library", n)
		}
		lc, found := e.library[s.LibID]
		if !found {
			return nil, fail(control.ENoRefresh, "library cue C%s was deleted", strconv.Quote(s.LibID))
		}
		parsed, perr := parseBody(lc.Body)
		if perr != nil {
			return nil, perr
		}
		s.Body, s.CycleMs, s.parsed, s.Loops = lc.Body, lc.CycleMs, parsed, lc.Loops
	case "SW":
		body, ok, err := str(c, 'B')
		if err != nil || !ok {
			return nil, firstErr(err, fail(control.EBadWord, "SW needs B"))
		}
		parsed, perr := parseBody(body)
		if perr != nil {
			return nil, perr
		}
		cyc, err := cycleWord(c)
		if err != nil {
			return nil, err
		}
		loops, err := loopsWord(c, 1)
		if err != nil {
			return nil, err
		}
		s.Body, s.CycleMs, s.Source, s.LibID, s.parsed, s.Loops = body, cyc, FromAPI, "", parsed, loops
		if w, ok, err := str(c, 'W'); err != nil {
			return nil, err
		} else if ok {
			s.Name = w
		}
	case "SN":
		w, ok, err := str(c, 'W')
		if err != nil || !ok {
			return nil, firstErr(err, fail(control.EBadWord, "SN needs W"))
		}
		s.Name = w
	case "SM":
		v, ok, err := intWord(c, 'V', 0, 100)
		if err != nil || !ok {
			return nil, firstErr(err, fail(control.EBadWord, "SM needs V"))
		}
		s.Max = v
	case "SH":
		h, ok, err := intWord(c, 'H', 0, 1)
		if err != nil || !ok {
			return nil, firstErr(err, fail(control.EBadWord, "SH needs H"))
		}
		s.Handling = Handling(h)
	case "SE":
		v, ok, err := intWord(c, 'E', 0, 1)
		if err != nil || !ok {
			return nil, firstErr(err, fail(control.EBadWord, "SE needs E"))
		}
		s.Enabled = v == 1
		if !s.Enabled {
			for _, d := range e.devices {
				d.player.stopSlot(n)
			}
		}
	case "SC":
		for _, d := range e.devices {
			d.player.stopSlot(n)
		}
		*s = Slot{Num: n, Enabled: true, Max: 100, Loops: 1}
	}
	return nil, nil
}

func firstErr(errs ...*cerr) *cerr {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func slotInfo(s *Slot) []string {
	src := string(s.Source)
	if s.Body == "" {
		src = "none"
	}
	b2i := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	return []string{
		fmt.Sprintf("S%d", s.Num), "W" + strconv.Quote(s.Name), "C" + strconv.Quote(s.LibID),
		"source:" + src, fmt.Sprintf("locked:%d", b2i(s.Locked)), fmt.Sprintf("max:%d", s.Max),
		fmt.Sprintf("handling:%d", s.Handling), fmt.Sprintf("loops:%d", s.Loops), fmt.Sprintf("enabled:%d", b2i(s.Enabled)),
		"B" + strconv.Quote(s.Body),
	}
}

// Slots returns a copy of all non-empty slots, sorted by number.
func (e *Engine) Slots() []Slot {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []Slot
	for _, s := range e.slots {
		if s.Body != "" || s.Name != "" || s.Locked {
			cp := *s
			cp.parsed = nil
			out = append(out, cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Num < out[j].Num })
	return out
}

// --- devices ---

func (e *Engine) execDevice(c *control.Command) ([]string, *cerr) {
	e.mu.Lock()
	defer e.mu.Unlock()
	sets, err := e.targets(c)
	if err != nil {
		return nil, err
	}
	devs := flatten(sets)
	if len(devs) == 0 {
		return nil, fail(control.EBadWord, "%s needs D or G", c.Code)
	}
	if c.Code == "DQ" {
		var out []string
		now := e.now()
		for _, d := range devs {
			out = append(out, fmt.Sprintf("D%d", d.Num), fmtKV("armed", b2s(d.Armed), "playing", b2s(d.player.busy() >= 0),
				"used", d.bucket.Used(now), "budget", d.bucket.Budget, "rate", d.bucket.Rate,
				"interval", d.MinIntervalMs, "maxcue", d.MaxCueMs, "capS", d.Caps.Shock, "capV", d.Caps.Vibrate))
		}
		return out, nil
	}
	var mode cue.Mode
	if c.Code == "DC" || c.Code == "DO" {
		v, ok := c.Words['M']
		if !ok {
			return nil, fail(control.EBadWord, "%s needs M", c.Code)
		}
		mode = cue.Mode(v.Mode)
	}
	switch c.Code {
	case "DA", "DO":
		v, ok, err := intWord(c, 'E', 0, 1)
		if err != nil || !ok {
			return nil, firstErr(err, fail(control.EBadWord, "%s needs E", c.Code))
		}
		for _, d := range devs {
			if c.Code == "DA" {
				d.Armed = v == 1
				if !d.Armed {
					d.player.stop()
				}
			} else {
				d.Allowed[mode] = v == 1
			}
		}
		return nil, nil
	}
	if err := need(c, "V"); err != nil {
		return nil, err
	}
	v, _, verr := num(c, 'V', 0, 1e9)
	if verr != nil {
		return nil, verr
	}
	for _, d := range devs {
		switch c.Code {
		case "DI":
			if int(v)%cue.GridMs != 0 || v < cue.GridMs {
				return nil, fail(control.EBadWord, "V must be a multiple of %d", cue.GridMs)
			}
			d.MinIntervalMs = int(v)
		case "DL":
			d.MaxCueMs = int(v)
		case "DB":
			d.bucket.Budget = v
		case "DR":
			d.bucket.Rate = v
		case "DE":
			d.MaxShockMs = int(v)
		case "DC":
			if v > 100 {
				return nil, fail(control.EBadWord, "V must be 0 to 100")
			}
			switch mode {
			case cue.Shock:
				d.Caps.Shock = int(v)
			case cue.Vibrate:
				d.Caps.Vibrate = int(v)
			default:
				return nil, fail(control.EBadWord, "beep has no cap")
			}
		}
	}
	return nil, nil
}

func b2s(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// --- groups ---

func (e *Engine) execGroup(c *control.Command) ([]string, *cerr) {
	e.mu.Lock()
	defer e.mu.Unlock()
	name, ok, err := str(c, 'G')
	if err != nil {
		return nil, err
	}
	if c.Code == "GL" {
		names := make([]string, 0, len(e.groups))
		for k := range e.groups {
			if !ok || k == name {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		var out []string
		for _, k := range names {
			ds := make([]string, len(e.groups[k]))
			for i, n := range e.groups[k] {
				ds[i] = strconv.Itoa(n)
			}
			out = append(out, "G"+strconv.Quote(k), "D"+strings.Join(ds, ","))
		}
		return out, nil
	}
	if !ok || name == "" {
		return nil, fail(control.EBadWord, "%s needs G", c.Code)
	}
	switch c.Code {
	case "GS":
		v, ok := c.Words['D']
		if !ok {
			return nil, fail(control.EBadWord, "GS needs D")
		}
		var nums []int
		for _, f := range v.List {
			if _, ok := e.devices[int(f)]; !ok {
				return nil, fail(control.EDeviceUnknown, "device not found D%g", f)
			}
			nums = append(nums, int(f))
		}
		e.groups[name] = nums
	case "GD":
		if _, ok := e.groups[name]; !ok {
			return nil, fail(control.EDeviceUnknown, "group not found G%s", strconv.Quote(name))
		}
		delete(e.groups, name)
	}
	return nil, nil
}

// --- bridge settings ---

func (e *Engine) execBridge(c *control.Command) ([]string, *cerr) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := need(c, "V"); err != nil {
		return nil, err
	}
	switch c.Code {
	case "BO":
		v, _, err := intWord(c, 'V', 0, 1)
		if err != nil {
			return nil, err
		}
		e.overflow = Overflow(v)
	case "BV":
		v, _, err := intWord(c, 'V', 0, 2)
		if err != nil {
			return nil, err
		}
		e.verbose = v
	case "BR":
		v, _, err := num(c, 'V', 1, 1000)
		if err != nil {
			return nil, err
		}
		e.rate = v
	case "BI":
		v, _, err := num(c, 'V', 0, 100)
		if err != nil {
			return nil, err
		}
		e.global = v
	}
	return nil, nil
}
