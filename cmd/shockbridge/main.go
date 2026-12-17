// Command shockbridge runs the bridge.
//
// The default build opens the desktop app (window and tray). Pass -headless,
// or build with -tags headless, to run without any GUI: the bridge then only
// serves the control API on a local WebSocket.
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
	"strconv"
	"strings"
	"syscall"

	"github.com/atmega168/ShockBridge/internal/bridge"
	"github.com/atmega168/ShockBridge/internal/config"
	"github.com/atmega168/ShockBridge/internal/secrets"
)

type options struct {
	settings  string
	listen    string
	setSecret string
	mocks     int
	arm       string
	verbose   bool
	headless  bool
	minimized bool
}

func main() {
	defPath, _ := config.DefaultPath()
	var o options
	flag.StringVar(&o.settings, "settings", defPath, "settings file")
	flag.StringVar(&o.listen, "listen", "", "control API address, default from settings or "+bridge.DefaultListen)
	flag.StringVar(&o.setSecret, "set-secret", "", "store a secret for a keyring entry such as account:home, read from stdin, then exit")
	flag.IntVar(&o.mocks, "mock", 0, "add this many mock devices after the configured ones; they only log what they would do")
	flag.StringVar(&o.arm, "arm", "", `arm devices at start: "all" or a list of device numbers such as 1,2 (devices start disarmed otherwise)`)
	flag.BoolVar(&o.verbose, "v", false, "debug logging")
	flag.BoolVar(&o.minimized, "minimized", false, "start with the window hidden in the tray")
	addGUIFlags(&o)
	flag.Parse()

	level := slog.LevelInfo
	if o.verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	if o.setSecret != "" {
		store := secrets.Fallback{Primary: secrets.Keyring{}}
		fmt.Fprintf(os.Stderr, "Secret for %s: ", o.setSecret)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if err := store.Set(o.setSecret, strings.TrimSpace(line)); err != nil {
			fmt.Fprintln(os.Stderr, "\nkeyring:", err)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "\nsaved")
		return
	}

	b, err := bridge.Open(o.settings, log)
	if err != nil {
		log.Error("settings", "path", o.settings, "err", err)
		os.Exit(1)
	}
	defer b.Close()
	if o.listen != "" {
		b.Listen = o.listen
	}
	b.AddMocks(o.mocks)
	if o.arm != "" {
		nums, err := parseArm(o.arm)
		if err == nil {
			err = b.Arm(nums)
		}
		if err != nil {
			log.Error("arm", "err", err)
			os.Exit(1)
		}
	}
	log.Info("settings loaded", "path", o.settings, "devices", len(b.Eng.Devices()))

	if o.headless {
		if err := runHeadless(b, log); err != nil {
			log.Error("server", "err", err)
			b.Close()
			os.Exit(1)
		}
		return
	}
	if err := runGUI(b, o); err != nil {
		log.Error("app", "err", err)
		b.Close()
		os.Exit(1)
	}
}

func parseArm(s string) ([]int, error) {
	if strings.EqualFold(s, "all") {
		return nil, nil
	}
	var out []int
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil || n < 1 {
			return nil, fmt.Errorf("-arm: %q is not a device number", f)
		}
		out = append(out, n)
	}
	return out, nil
}

func runHeadless(b *bridge.Bridge, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	b.OnLog(func(l bridge.LogLine) { log.Info(l.Text) })
	err := b.Serve(ctx)
	if ctx.Err() != nil {
		log.Info("stopping")
		return nil
	}
	return err
}
