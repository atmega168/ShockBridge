// Command shockbridge runs the bridge. This build is headless: it serves the
// control API on a local WebSocket. The desktop shell comes in a later milestone.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/atmega168/ShockBridge/internal/device"
	"github.com/atmega168/ShockBridge/internal/device/mock"
	"github.com/atmega168/ShockBridge/internal/engine"
	"github.com/atmega168/ShockBridge/internal/server"
	"github.com/atmega168/ShockBridge/internal/shell"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:47170", "control API address (keep it on 127.0.0.1)")
	mocks := flag.Int("mock", 0, "add this many mock devices (numbered from 1) that only log what they would do")
	verbose := flag.Bool("v", false, "debug logging")
	flag.Parse()

	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	eng := engine.New()
	defer eng.Close()
	for i := 1; i <= *mocks; i++ {
		eng.AddDevice(engine.DeviceConfig{
			Num: i, Name: fmt.Sprintf("Mock %d", i),
			Driver:     &loggingMock{Driver: mock.New(device.Caps{MinInterval: 50 * time.Millisecond, CanStop: true}), log: log, num: i},
			Caps:       engine.Caps{Shock: 100, Vibrate: 100},
			DoseBudget: 100, CooldownRate: 1,
		})
	}
	if *verbose {
		eng.Subscribe(func(l string) { log.Debug("event", "line", l) })
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := server.New(eng, log)
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe(ctx, *listen) }()

	var sh shell.Shell = shell.Headless{}
	go func() { _ = sh.Run(ctx, nil) }()

	select {
	case <-ctx.Done():
		log.Info("stopping")
	case err := <-errc:
		if err != nil {
			log.Error("server", "err", err)
			eng.Close()
			os.Exit(1)
		}
	}
}

// loggingMock logs each command a mock device receives.
type loggingMock struct {
	*mock.Driver
	log *slog.Logger
	num int
}

func (m *loggingMock) Send(ctx context.Context, op device.Op, value int, d time.Duration) error {
	m.log.Info("mock device", "device", m.num, "op", op.String(), "value", value, "ms", d.Milliseconds())
	return m.Driver.Send(ctx, op, value, d)
}
