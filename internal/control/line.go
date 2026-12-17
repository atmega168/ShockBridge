// Package control parses and formats control API lines.
//
// A line is a two-letter code followed by words, each a letter and a value:
//
//	PL S1 D1,2 L2 N7 ; play slot 1 twice on devices 1 and 2, request ID 7
//
// The grammar is in the spec doc "Shock bridge: control API and cue syntax".
package control

import (
	"fmt"
	"strconv"
	"strings"
)

// MaxLineLength is the longest accepted line in bytes.
const MaxLineLength = 4096

// Kind is the type of a word's value.
type Kind uint8

const (
	KindNumber Kind = iota + 1
	KindList
	KindString
	KindMode
)

// Value is the value of one word.
type Value struct {
	Kind Kind
	Num  float64   // KindNumber
	List []float64 // KindList (also holds a single number for convenience)
	Str  string    // KindString
	Mode byte      // KindMode: 'S', 'V' or 'B'
}

// Command is one parsed line.
type Command struct {
	Code  string         // upper case, e.g. "PL"
	Words map[byte]Value // keyed by upper-case letter; never contains 'N'
	ID    *int64         // request ID from the N word, echoed in the reply
}

// Has reports whether the command carries the word letter.
func (c *Command) Has(letter byte) bool { _, ok := c.Words[letter]; return ok }

// Error is a rejected line. Code is the spec's error number (E1, E2, ...).
type Error struct {
	Code int
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("E%d %s", e.Code, e.Msg) }

// Error codes from the spec.
const (
	EMalformed     = 1
	EUnknownCode   = 2
	EBadWord       = 3
	ECueNotFound   = 4
	ECueParse      = 5
	EDeviceUnknown = 6
	EDose          = 7
	ETooLong       = 8
	EDisarmed      = 9
	EModeBlocked   = 10
	EIgnored       = 11
	ETransport     = 12
	ESlotEmpty     = 13
	EChannel       = 14
	ESlotLocked    = 15
	ENoRefresh     = 16
)

func errf(code int, format string, args ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// SplitLines splits one WebSocket message into lines, skipping blank ones.
func SplitLines(msg string) []string {
	var out []string
	for _, l := range strings.Split(msg, "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// Parse parses one line. A line that is only a comment returns (nil, nil).
func Parse(line string) (*Command, error) {
	if len(line) > MaxLineLength {
		return nil, errf(EBadWord, "line too long")
	}
	p := &parser{s: line}
	p.skip()
	if p.eof() {
		return nil, nil
	}
	if p.pos+1 >= len(p.s) || !isLetter(p.s[p.pos]) || !isLetter(p.s[p.pos+1]) {
		return nil, errf(EMalformed, "no code at col:%d", p.pos+1)
	}
	cmd := &Command{Code: strings.ToUpper(p.s[p.pos : p.pos+2]), Words: map[byte]Value{}}
	p.pos += 2
	if !p.eof() && !isSpace(p.s[p.pos]) && p.s[p.pos] != ';' && p.s[p.pos] != '(' {
		return nil, errf(EMalformed, "code must be two letters at col:1")
	}
	for {
		p.skip()
		if p.eof() {
			return cmd, nil
		}
		col := p.pos + 1
		letter := upper(p.s[p.pos])
		if !isLetter(letter) {
			return nil, errf(EBadWord, "expected a word at col:%d", col)
		}
		p.pos++
		if letter == 'N' {
			v, err := p.number()
			if err != nil || v.Kind != KindNumber || v.Num != float64(int64(v.Num)) {
				return nil, errf(EBadWord, "N must be an integer at col:%d", col)
			}
			if cmd.ID != nil {
				return nil, errf(EBadWord, "N given twice at col:%d", col)
			}
			id := int64(v.Num)
			cmd.ID = &id
			continue
		}
		if _, dup := cmd.Words[letter]; dup {
			return nil, errf(EBadWord, "%c given twice at col:%d", letter, col)
		}
		var v Value
		var err error
		switch {
		case letter == 'M':
			v, err = p.mode()
		case !p.eof() && p.s[p.pos] == '"':
			v, err = p.str()
		default:
			v, err = p.number()
		}
		if err != nil {
			if e, ok := err.(*Error); ok {
				return nil, e
			}
			return nil, errf(EBadWord, "bad value for %c at col:%d", letter, col)
		}
		cmd.Words[letter] = v
	}
}

type parser struct {
	s   string
	pos int
}

func (p *parser) eof() bool { return p.pos >= len(p.s) }

// skip skips whitespace and comments.
func (p *parser) skip() {
	for !p.eof() {
		switch c := p.s[p.pos]; {
		case isSpace(c):
			p.pos++
		case c == ';':
			p.pos = len(p.s)
		case c == '(':
			end := strings.IndexByte(p.s[p.pos:], ')')
			if end < 0 {
				p.pos = len(p.s)
			} else {
				p.pos += end + 1
			}
		default:
			return
		}
	}
}

func (p *parser) mode() (Value, error) {
	if p.eof() {
		return Value{}, errf(EBadWord, "M needs S, V or B")
	}
	m := upper(p.s[p.pos])
	if m != 'S' && m != 'V' && m != 'B' {
		return Value{}, errf(EBadWord, "M needs S, V or B at col:%d", p.pos+1)
	}
	p.pos++
	return Value{Kind: KindMode, Mode: m}, nil
}

func (p *parser) str() (Value, error) {
	start := p.pos + 1
	var b strings.Builder
	for i := start; i < len(p.s); i++ {
		switch c := p.s[i]; c {
		case '\\':
			if i+1 < len(p.s) && (p.s[i+1] == '"' || p.s[i+1] == '\\') {
				b.WriteByte(p.s[i+1])
				i++
				continue
			}
			b.WriteByte(c)
		case '"':
			p.pos = i + 1
			return Value{Kind: KindString, Str: b.String()}, nil
		default:
			b.WriteByte(c)
		}
	}
	return Value{}, errf(EMalformed, "unbalanced quotes at col:%d", start)
}

// number reads a number or a comma-separated list of numbers.
func (p *parser) number() (Value, error) {
	var nums []float64
	for {
		start := p.pos
		if !p.eof() && p.s[p.pos] == '-' {
			p.pos++
		}
		for !p.eof() && (isDigit(p.s[p.pos]) || p.s[p.pos] == '.') {
			p.pos++
		}
		f, err := strconv.ParseFloat(p.s[start:p.pos], 64)
		if err != nil {
			return Value{}, err
		}
		nums = append(nums, f)
		if p.eof() || p.s[p.pos] != ',' {
			break
		}
		p.pos++
	}
	if !p.eof() && !isSpace(p.s[p.pos]) && p.s[p.pos] != ';' && p.s[p.pos] != '(' {
		return Value{}, fmt.Errorf("trailing characters")
	}
	if len(nums) == 1 {
		return Value{Kind: KindNumber, Num: nums[0], List: nums}, nil
	}
	return Value{Kind: KindList, List: nums}, nil
}

func isSpace(c byte) bool  { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }
func isDigit(c byte) bool  { return c >= '0' && c <= '9' }
func isLetter(c byte) bool { c = upper(c); return c >= 'A' && c <= 'Z' }
func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 32
	}
	return c
}

// Quote returns s as a control API string word value.
func Quote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

// OK formats a success reply. kv are key:value pairs, already formatted.
func OK(id *int64, kv ...string) string { return reply("ok", id, kv) }

// Err formats an error reply.
func Err(id *int64, e *Error) string {
	head := fmt.Sprintf("err E%d", e.Code)
	if id != nil {
		head += fmt.Sprintf(" N%d", *id)
	}
	return head + " " + e.Msg
}

func reply(head string, id *int64, kv []string) string {
	var b strings.Builder
	b.WriteString(head)
	if id != nil {
		fmt.Fprintf(&b, " N%d", *id)
	}
	for _, s := range kv {
		b.WriteByte(' ')
		b.WriteString(s)
	}
	return b.String()
}
