// Package pishock drives PiShock shockers through the V3 cloud API.
package pishock

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/atmega168/ShockBridge/internal/device"
)

// DefaultBaseURL is the PiShock V3 API.
const DefaultBaseURL = "https://api.pishock.com"

// Duration limits of the operate endpoints.
const (
	MinDuration = 16 * time.Millisecond
	MaxDuration = 15000 * time.Millisecond
)

// HTTP sends commands with POST /Shockers/OperateById/{id}, or
// /Shockers/OperateByShare/{code} when ShareCode is set. The hub must run
// V3 firmware.
type HTTP struct {
	BaseURL   string // DefaultBaseURL when empty
	APIKey    string // sent as X-PiShock-Api-Key
	ShockerID string // own shocker
	ShareCode string // shocker shared with this account; used instead of ShockerID
	Name      string // shown in the PiShock logs
	UserAgent string
	Client    *http.Client
}

type operate struct {
	Operation int    `json:"Operation"`
	Intensity int    `json:"Intensity"`
	Duration  int    `json:"Duration"`
	AgentName string `json:"AgentName,omitempty"`
}

func (h *HTTP) Caps() device.Caps {
	return device.Caps{
		MinDuration: MinDuration,
		MaxDuration: MaxDuration,
		MinInterval: 300 * time.Millisecond,
		CanStop:     false, // the HTTP API has no stop; a command runs to its end
	}
}

func (h *HTTP) Send(ctx context.Context, op device.Op, value int, d time.Duration) error {
	code, ok := map[device.Op]int{device.Shock: 0, device.Vibrate: 1, device.Beep: 2}[op]
	if !ok {
		return fmt.Errorf("pishock: unsupported op %v", op)
	}
	ms := int(min(max(d, MinDuration), MaxDuration) / time.Millisecond)
	body, err := json.Marshal(operate{Operation: code, Intensity: min(max(value, 0), 100), Duration: ms, AgentName: h.Name})
	if err != nil {
		return err
	}
	base := h.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	path := "/Shockers/OperateById/" + url.PathEscape(h.ShockerID)
	if h.ShareCode != "" {
		path = "/Shockers/OperateByShare/" + url.PathEscape(h.ShareCode)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	ua := h.UserAgent
	if ua == "" {
		ua = "ShockBridge/0.1"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ua)
	req.Header.Set("X-PiShock-Api-Key", h.APIKey)
	client := h.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("pishock: %w", err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if msg, ok := statusText[resp.StatusCode]; ok {
		return fmt.Errorf("pishock: %s (%d)", msg, resp.StatusCode)
	}
	return fmt.Errorf("pishock: HTTP %d", resp.StatusCode)
}

// Stop does nothing: the PiShock HTTP API cannot cut a running command short.
func (h *HTTP) Stop(context.Context) error { return nil }

func (h *HTTP) Close() error { return nil }

// statusText maps the documented error codes of the operate endpoints.
var statusText = map[int]string{
	401: "API key refused",
	403: "forbidden",
	404: "share code not found",
	405: "operation not allowed on this share",
	406: "hub is not on V3 firmware",
	410: "share is locked",
	412: "intensity out of range",
	416: "duration out of range",
	503: "share or shocker is paused",
}
