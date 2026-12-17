// Package openshock drives OpenShock shockers through the cloud API.
package openshock

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/atmega168/ShockBridge/internal/device"
)

// DefaultBaseURL is the public OpenShock API. Self-hosted servers use their own.
const DefaultBaseURL = "https://api.openshock.app"

// Duration limits of POST /2/shockers/control.
const (
	MinDuration = 300 * time.Millisecond
	MaxDuration = 65535 * time.Millisecond
)

// HTTP sends commands with POST /2/shockers/control. The token needs the
// shockers.use permission.
type HTTP struct {
	BaseURL   string       // DefaultBaseURL when empty
	Token     string       // sent as the OpenShockToken header
	ShockerID string       // shocker UUID
	UserAgent string       // required by the API; empty gets a default
	Name      string       // shown in the OpenShock logs as the sender
	Client    *http.Client // http.DefaultClient when nil
}

type control struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Intensity int    `json:"intensity"`
	Duration  int    `json:"duration"`
	Exclusive bool   `json:"exclusive"`
}

type controlRequest struct {
	Shocks     []control `json:"shocks"`
	CustomName string    `json:"customName,omitempty"`
}

func (h *HTTP) Caps() device.Caps {
	return device.Caps{
		MinDuration: MinDuration,
		MaxDuration: MaxDuration,
		MinInterval: MinDuration,
		CanStop:     true,
		Replaces:    true, // firmware 1.6.0 replaces the running command
	}
}

func (h *HTTP) Send(ctx context.Context, op device.Op, value int, d time.Duration) error {
	typ := map[device.Op]string{device.Shock: "Shock", device.Vibrate: "Vibrate", device.Beep: "Sound", device.Stop: "Stop"}[op]
	if typ == "" {
		return fmt.Errorf("openshock: unsupported op %v", op)
	}
	ms := int(min(max(d, MinDuration), MaxDuration) / time.Millisecond)
	return h.post(ctx, control{ID: h.ShockerID, Type: typ, Intensity: min(max(value, 0), 100), Duration: ms})
}

func (h *HTTP) Stop(ctx context.Context) error {
	return h.post(ctx, control{ID: h.ShockerID, Type: "Stop", Duration: int(MinDuration / time.Millisecond)})
}

func (h *HTTP) Close() error { return nil }

func (h *HTTP) post(ctx context.Context, c control) error {
	body, err := json.Marshal(controlRequest{Shocks: []control{c}, CustomName: h.Name})
	if err != nil {
		return err
	}
	base := h.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/2/shockers/control", bytes.NewReader(body))
	if err != nil {
		return err
	}
	ua := h.UserAgent
	if ua == "" {
		ua = "ShockBridge/0.1"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ua)
	req.Header.Set("OpenShockToken", h.Token)
	client := h.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("openshock: %w", err)
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("openshock: token refused or missing shockers.use permission (%d)", resp.StatusCode)
	case http.StatusNotFound:
		return fmt.Errorf("openshock: shocker not found")
	case http.StatusPreconditionFailed:
		return fmt.Errorf("openshock: shocker paused, offline or not permitted: %s", detail(msg))
	}
	return fmt.Errorf("openshock: HTTP %d: %s", resp.StatusCode, detail(msg))
}

// detail extracts a short message from an error body without echoing secrets.
func detail(b []byte) string {
	var pd struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	if json.Unmarshal(b, &pd) == nil && (pd.Title != "" || pd.Detail != "") {
		return strings.TrimSpace(pd.Title + " " + pd.Detail)
	}
	s := strings.TrimSpace(string(b))
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}
