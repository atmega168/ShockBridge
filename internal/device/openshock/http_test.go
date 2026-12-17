package openshock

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
	var got controlRequest
	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2/shockers/control" || r.Method != http.MethodPost {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		hdr = r.Header
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	h := &HTTP{BaseURL: srv.URL, Token: "tok", ShockerID: "uuid-1", Name: "ShockBridge"}
	if err := h.Send(context.Background(), device.Vibrate, 40, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if hdr.Get("OpenShockToken") != "tok" || hdr.Get("User-Agent") == "" {
		t.Errorf("headers %v", hdr)
	}
	c := got.Shocks[0]
	if c.ID != "uuid-1" || c.Type != "Vibrate" || c.Intensity != 40 || c.Duration != 300 || got.CustomName != "ShockBridge" {
		t.Errorf("body %+v", got)
	}
	if err := h.Stop(context.Background()); err != nil || got.Shocks[0].Type != "Stop" {
		t.Errorf("stop: %v %+v", err, got)
	}
}

func TestErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPreconditionFailed)
		w.Write([]byte(`{"title":"Shocker paused","detail":"x"}`))
	}))
	defer srv.Close()
	h := &HTTP{BaseURL: srv.URL, Token: "secret-token", ShockerID: "s"}
	err := h.Send(context.Background(), device.Shock, 10, time.Second)
	if err == nil || !strings.Contains(err.Error(), "Shocker paused") || strings.Contains(err.Error(), "secret-token") {
		t.Fatal(err)
	}
}
