package server

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/atmega168/ShockBridge/internal/device"
	"github.com/atmega168/ShockBridge/internal/device/mock"
	"github.com/atmega168/ShockBridge/internal/engine"
)

func start(t *testing.T) (*Server, string) {
	t.Helper()
	eng := engine.New()
	eng.AddDevice(engine.DeviceConfig{Num: 1, Driver: mock.New(device.Caps{MinInterval: 50 * time.Millisecond, CanStop: true}),
		Caps: engine.Caps{Shock: 50, Vibrate: 100}, DoseBudget: 100, CooldownRate: 1})
	s := New(eng, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go s.Serve(ctx, ln)
	t.Cleanup(func() { cancel(); eng.Close() })
	return s, "ws://" + ln.Addr().String()
}

func dial(t *testing.T, url string, hdr http.Header) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: hdr})
	return c, err
}

func send(t *testing.T, c *websocket.Conn, line string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(line)); err != nil {
		t.Fatal(err)
	}
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if s := string(data); !strings.HasPrefix(s, "ev ") {
			return s
		}
	}
}

func TestSession(t *testing.T) {
	s, url := start(t)
	c, err := dial(t, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if got := send(t, c, `BH W"Test console" X"v0.1" N1`); got != "ok N1 name:ShockBridge version:0.1.0 proto:1 client:1" {
		t.Fatal(got)
	}
	if got := send(t, c, "ZZ N2"); got != "err E2 N2 unknown code ZZ" {
		t.Fatal(got)
	}
	if got := send(t, c, `CW C"hit" B"S30 ~"`); got != "ok period:1" {
		t.Fatal(got)
	}
	cl := s.Clients()
	if len(cl) != 1 || cl[0].Name != "Test console" {
		t.Fatalf("clients %+v", cl)
	}
}

func TestBrowserOriginRefused(t *testing.T) {
	_, url := start(t)
	_, err := dial(t, url, http.Header{"Origin": []string{"https://evil.example"}})
	if err == nil {
		t.Fatal("a cross-origin browser page must not connect")
	}
}

func TestKick(t *testing.T) {
	s, url := start(t)
	c, err := dial(t, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	send(t, c, "BK")
	s.Kick(1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, data, err := c.Read(ctx)
	if err != nil || string(data) != "ev kicked" {
		t.Fatalf("got %q %v", data, err)
	}
	if _, _, err := c.Read(ctx); err == nil {
		t.Fatal("connection should close after kick")
	}
}

func TestWatchdogStopsPlay(t *testing.T) {
	_, url := start(t)
	c, err := dial(t, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	send(t, c, "DA D1 E1")
	send(t, c, `SW S1 T100 L0 B"V30"`)
	if got := send(t, c, "PL S1 D1"); got != "ok" {
		t.Fatal(got)
	}
	// Keep it alive for 1.5 s with BK, then go quiet.
	for range 5 {
		time.Sleep(300 * time.Millisecond)
		send(t, c, "BK")
	}
	if got := send(t, c, "DQ D1"); !strings.Contains(got, "playing:1") {
		t.Fatalf("fed watchdog should keep playing: %s", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal("no timeout event:", err)
		}
		if strings.HasPrefix(string(data), "ev timeout S1") {
			break
		}
	}
	if got := send(t, c, "DQ D1"); !strings.Contains(got, "playing:0 ") {
		t.Fatalf("play should stop after the watchdog: %s", got)
	}
}
