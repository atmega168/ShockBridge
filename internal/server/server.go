// Package server serves the control API over a local WebSocket.
package server

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/atmega168/ShockBridge/internal/control"
	"github.com/atmega168/ShockBridge/internal/engine"
)

// ProtocolVersion is reported by BH.
const ProtocolVersion = 1

// DefaultWatchdog is how long a client may stay silent before the plays it
// started stop. BW changes it per client; any line or BK resets it.
const DefaultWatchdog = time.Second

// ClientInfo describes one connected client.
type ClientInfo struct {
	ID          int
	Name        string // from BH, empty until sent
	Description string
	Addr        string
	Since       time.Time
}

// Server accepts control API clients.
type Server struct {
	eng *engine.Engine
	log *slog.Logger

	mu      sync.Mutex
	clients map[int]*client
	nextID  int
}

type client struct {
	info   ClientInfo
	out    chan string
	cancel context.CancelFunc

	mu       sync.Mutex
	watchdog time.Duration
	lastLine time.Time
}

// New returns a server for eng.
func New(eng *engine.Engine, log *slog.Logger) *Server {
	return &Server{eng: eng, log: log, clients: map[int]*client{}}
}

// ListenAndServe serves on addr (for example 127.0.0.1:47170) until ctx ends.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln)
}

// Serve serves on ln until ctx ends.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		s.KickAll()
		_ = srv.Close()
	}()
	s.log.Info("listening", "addr", "ws://"+ln.Addr().String())
	err := srv.Serve(ln)
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// ServeHTTP upgrades a request to a control API session. Cross-origin
// browser pages are refused by websocket.Accept's default origin check, so
// a website cannot drive devices through the bridge.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(control.MaxLineLength * 16)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	s.mu.Lock()
	s.nextID++
	c := &client{
		info:     ClientInfo{ID: s.nextID, Addr: r.RemoteAddr, Since: time.Now()},
		out:      make(chan string, 256),
		cancel:   cancel,
		watchdog: DefaultWatchdog,
		lastLine: time.Now(),
	}
	s.clients[c.info.ID] = c
	s.mu.Unlock()
	s.log.Info("client connected", "client", c.info.ID, "addr", c.info.Addr)

	unsub := s.eng.Subscribe(func(line string) {
		select {
		case c.out <- line:
		default: // a client that does not read loses events, not the bridge
		}
	})
	defer func() {
		unsub()
		s.eng.StopOwner(c.info.ID, false) // plays end with the client that started them
		s.mu.Lock()
		delete(s.clients, c.info.ID)
		s.mu.Unlock()
		s.log.Info("client disconnected", "client", c.info.ID)
	}()

	go s.writer(ctx, conn, c)
	go s.watch(ctx, c)

	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			conn.CloseNow()
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		c.mu.Lock()
		c.lastLine = time.Now()
		c.mu.Unlock()
		for _, line := range control.SplitLines(string(data)) {
			if reply := s.handle(c, line); reply != "" {
				select {
				case c.out <- reply:
				case <-ctx.Done():
					return
				}
			}
		}
	}
}

func (s *Server) writer(ctx context.Context, conn *websocket.Conn, c *client) {
	for {
		select {
		case <-ctx.Done():
			conn.Close(websocket.StatusNormalClosure, "")
			return
		case line := <-c.out:
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Write(wctx, websocket.MessageText, []byte(line))
			cancel()
			if err != nil {
				c.cancel()
				return
			}
		}
	}
}

// watch stops the plays a client started when it goes quiet for longer than
// its watchdog. The client stays connected; its next line re-arms the watchdog.
func (s *Server) watch(ctx context.Context, c *client) {
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.mu.Lock()
			wd, last := c.watchdog, c.lastLine
			c.mu.Unlock()
			if time.Since(last) > wd {
				if s.eng.StopOwner(c.info.ID, true) {
					s.log.Warn("watchdog expired, stopped this client's playback", "client", c.info.ID)
				}
			}
		}
	}
}

// handle runs one line and returns the reply.
func (s *Server) handle(c *client, line string) string {
	cmd, err := control.Parse(line)
	if err != nil {
		return control.Err(nil, err.(*control.Error))
	}
	if cmd == nil {
		return ""
	}
	switch cmd.Code {
	case "BH":
		name, _ := cmd.Words['W']
		desc, _ := cmd.Words['X']
		s.mu.Lock()
		c.info.Name, c.info.Description = name.Str, desc.Str
		s.mu.Unlock()
		return control.OK(cmd.ID, "name:"+s.eng.Name, "version:"+s.eng.Version,
			fmt.Sprintf("proto:%d", ProtocolVersion), fmt.Sprintf("client:%d", c.info.ID))
	case "BK":
		return control.OK(cmd.ID)
	case "BW":
		v, ok := cmd.Words['T']
		if !ok || v.Kind != control.KindNumber || v.Num < 100 || v.Num > 600000 {
			return control.Err(cmd.ID, &control.Error{Code: control.EBadWord, Msg: "BW needs T 100 to 600000 ms"})
		}
		c.mu.Lock()
		c.watchdog = time.Duration(v.Num) * time.Millisecond
		c.lastLine = time.Now()
		c.mu.Unlock()
		return control.OK(cmd.ID)
	}
	kv, cerr := s.eng.ExecAs(cmd, c.info.ID)
	if cerr != nil {
		return control.Err(cmd.ID, cerr)
	}
	return control.OK(cmd.ID, kv...)
}

// Clients lists connected clients by ID.
func (s *Server) Clients() []ClientInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ClientInfo, 0, len(s.clients))
	for _, c := range s.clients {
		out = append(out, c.info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Kick disconnects one client after sending it "ev kicked".
func (s *Server) Kick(id int) bool {
	s.mu.Lock()
	c, ok := s.clients[id]
	s.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case c.out <- "ev kicked":
	default:
	}
	// Give the writer a moment to deliver the event.
	time.AfterFunc(100*time.Millisecond, c.cancel)
	return true
}

// KickAll disconnects every client.
func (s *Server) KickAll() {
	for _, ci := range s.Clients() {
		s.Kick(ci.ID)
	}
}

// String is used in logs.
func (ci ClientInfo) String() string {
	if ci.Name == "" {
		return "client " + strconv.Itoa(ci.ID) + " (" + ci.Addr + ")"
	}
	return ci.Name + " (" + strconv.Itoa(ci.ID) + ")"
}
