package pishock

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/atmega168/ShockBridge/internal/device"
)

func TestSend(t *testing.T) {
	var got map[string]any
	var path, key string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, key = r.URL.Path, r.Header.Get("X-PiShock-Api-Key")
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	h := &HTTP{BaseURL: srv.URL, APIKey: "k", ShockerID: "123", Name: "ShockBridge"}
	if err := h.Send(context.Background(), device.Shock, 150, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	if path != "/Shockers/OperateById/123" || key != "k" {
		t.Errorf("path %s key %s", path, key)
	}
	if got["Operation"] != 0.0 || got["Intensity"] != 100.0 || got["Duration"] != 15000.0 || got["AgentName"] != "ShockBridge" {
		t.Errorf("body %v", got)
	}
	h.ShareCode = "ABC"
	h.Send(context.Background(), device.Beep, 0, time.Millisecond)
	if path != "/Shockers/OperateByShare/ABC" || got["Operation"] != 2.0 || got["Duration"] != 16.0 {
		t.Errorf("share: %s %v", path, got)
	}
}

func TestErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(406) }))
	defer srv.Close()
	h := &HTTP{BaseURL: srv.URL, APIKey: "k", ShockerID: "1"}
	err := h.Send(context.Background(), device.Vibrate, 10, time.Second)
	if err == nil || !strings.Contains(err.Error(), "V3 firmware") {
		t.Fatal(err)
	}
	if h.Caps().CanStop {
		t.Fatal("PiShock HTTP cannot stop")
	}
}
