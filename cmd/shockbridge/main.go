// Command shockbridge runs the bridge. This build is headless: it serves the
// control API on a local WebSocket. The desktop shell comes in a later milestone.
//
// Devices come from the settings file (see internal/config). API keys live in
// the system keyring; store one with:
//
//	shockbridge -set-secret account:<id>
//
// On machines without a keyring, SHOCKBRIDGE_SECRET_ACCOUNT_<ID> is read instead.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/atmega168/ShockBridge/internal/config"
	"github.com/atmega168/ShockBridge/internal/device"
	"github.com/atmega168/ShockBridge/internal/device/mock"
	"github.com/atmega168/ShockBridge/internal/engine"
	"github.com/atmega168/ShockBridge/internal/secrets"
	"github.com/atmega168/ShockBridge/internal/server"
	"github.com/atmega168/ShockBridge/internal/shell"
)

func main() {
	defPath, _ := config.DefaultPath()
	settingsPath := flag.String("settings", defPath, "settings file")
	listen := flag.String("listen", "", "control API address, default from settings or 127.0.0.1:47170")
	setSecret := flag.String("set-secret", "", "store a secret for a keyring entry such as account:home, read from stdin, then exit")
	mocks := flag.Int("mock", 0, "add this many mock devices after the configured ones; they only log what they would do")
	verbose := flag.Bool("v", false, "debug logging")
	flag.Parse()

	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	store := secrets.Fallback{Primary: secrets.Keyring{}}
	if *setSecret != "" {
		fmt.Fprintf(os.Stderr, "Secret for %s: ", *setSecret)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if err := store.Set(*setSecret, strings.TrimSpace(line)); err != nil {
			fmt.Fprintln(os.Stderr, "\nkeyring:", err)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "\nsaved")
		return
	}

	settings, err := config.Load(*settingsPath)
	if err != nil {
		log.Error("settings", "err", err)
		os.Exit(1)
	}
	if *listen == "" {
		*listen = settings.Listen
	}
	if *listen == "" {
		*listen = "127.0.0.1:47170"
	}

	eng := engine.New()
	defer eng.Close()
	devs, err := settings.Build(store, "ShockBridge/"+eng.Version)
	if err != nil {
		log.Error("devices", "err", err)
		os.Exit(1)
	}
	for _, d := range devs {
		eng.AddDevice(d)
	}
	for _, g := range settings.Groups {
		if err := eng.SetGroup(g.Name, g.Devices); err != nil {
			log.Error("groups", "err", err)
			os.Exit(1)
		}
	}
	log.Info("settings loaded", "path", *settingsPath, "devices", len(devs))
	for i := 1; i <= *mocks; i++ {
		eng.AddDevice(engine.DeviceConfig{
			Num: len(devs) + i, Name: fmt.Sprintf("Mock %d", i),
			Driver:     &loggingMock{Driver: mock.New(device.Caps{MinInterval: 50 * time.Millisecond, CanStop: true}), log: log, num: len(devs) + i},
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
