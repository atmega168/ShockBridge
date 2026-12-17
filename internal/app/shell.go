//go:build !headless

// Package app is the Wails desktop shell. It talks to the core only through
// internal/bridge, so another toolkit can replace it.
package app

import (
	"context"
	"embed"
	"io/fs"
	"runtime"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/atmega168/ShockBridge/internal/bridge"
)

//go:embed frontend
var frontend embed.FS

//go:embed assets/icon.png
var appIcon []byte

//go:embed assets/tray.png
var trayIcon []byte

//go:embed assets/tray-mac.png
var trayMacIcon []byte

const appID = "com.atmega168.shockbridge"

// Shell owns the window, tray, start at sign-in and the global shortcut.
type Shell struct {
	app    *application.App
	window *application.WebviewWindow
	b      *bridge.Bridge

	mu        sync.Mutex
	hotkey    string
	pauseItem *application.MenuItem
	loginItem *application.MenuItem
	paused    bool
}

// Options for Run.
type Options struct {
	// Minimized starts with the window hidden (used when started at sign-in).
	Minimized bool
}

// Run shows the desktop app until the user quits. The control API server
// runs for the whole time.
func Run(b *bridge.Bridge, opt Options) error {
	sh := &Shell{b: b}
	svc := &Service{b: b, shell: sh}
	assets, _ := fs.Sub(frontend, "frontend")

	sh.app = application.New(application.Options{
		Name:        "ShockBridge",
		Description: "Local bridge for shock, vibrate and beep devices",
		Icon:        appIcon,
		Services:    []application.Service{application.NewService(svc)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:               appID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) { sh.show() },
		},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyAccessory,
		},
		OnShutdown: func() { b.Eng.StopAll() },
	})

	sh.window = sh.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:      "main",
		Title:     "ShockBridge",
		Width:     1100,
		Height:    760,
		MinWidth:  820,
		MinHeight: 560,
		Hidden:    opt.Minimized,
		URL:       "/",
	})
	sh.window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		sh.window.Hide()
		e.Cancel()
	})

	sh.buildTray()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		if err := b.Serve(ctx); err != nil {
			b.Log.Error("control server", "err", err)
		}
	}()

	if keys := b.Settings().StopAllHotkey; keys != "" {
		if err := sh.bindStopAll(keys); err != nil {
			b.Log.Warn("stop all shortcut", "keys", keys, "err", err)
		}
	}
	return sh.app.Run()
}

func (sh *Shell) show() {
	sh.window.Show()
	sh.window.Focus()
}

func (sh *Shell) buildTray() {
	tray := sh.app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(trayMacIcon)
	} else {
		tray.SetIcon(trayIcon)
	}
	tray.SetTooltip("ShockBridge")

	menu := sh.app.NewMenu()
	menu.Add("Open ShockBridge").OnClick(func(*application.Context) { sh.show() })
	menu.AddSeparator()
	menu.Add("Stop all").OnClick(func(*application.Context) { sh.b.Eng.StopAll() })
	sh.pauseItem = menu.Add("Pause all")
	sh.pauseItem.OnClick(func(*application.Context) { sh.togglePause() })
	menu.AddSeparator()
	sh.loginItem = menu.AddCheckbox("Start at sign-in", sh.startAtLogin())
	sh.loginItem.OnClick(func(c *application.Context) {
		if err := sh.setStartAtLogin(sh.loginItem.Checked()); err != nil {
			sh.b.Log.Warn("start at sign-in", "err", err)
			sh.loginItem.SetChecked(sh.startAtLogin())
		}
	})
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { sh.app.Quit() })
	tray.SetMenu(menu)
	tray.OnClick(func() { sh.show() })
}

func (sh *Shell) togglePause() {
	sh.mu.Lock()
	sh.paused = !sh.paused
	p := sh.paused
	sh.mu.Unlock()
	if p {
		sh.b.Exec("PP")
		sh.pauseItem.SetLabel("Resume all")
	} else {
		sh.b.Exec("PR")
		sh.pauseItem.SetLabel("Pause all")
	}
}

func (sh *Shell) setPaused(p bool) {
	sh.mu.Lock()
	sh.paused = p
	sh.mu.Unlock()
	if p {
		sh.pauseItem.SetLabel("Resume all")
	} else {
		sh.pauseItem.SetLabel("Pause all")
	}
}

func (sh *Shell) isPaused() bool {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return sh.paused
}

func (sh *Shell) startAtLogin() bool {
	on, err := sh.app.Autostart.IsEnabled()
	return err == nil && on
}

func (sh *Shell) setStartAtLogin(on bool) error {
	var err error
	if on {
		err = sh.app.Autostart.EnableWithOptions(application.AutostartOptions{
			Identifier: appID,
			Arguments:  []string{"-minimized"},
		})
	} else {
		err = sh.app.Autostart.Disable()
	}
	if sh.loginItem != nil {
		sh.loginItem.SetChecked(sh.startAtLogin())
	}
	return err
}

func (sh *Shell) bindStopAll(keys string) error {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.hotkey != "" {
		_ = sh.app.GlobalShortcut.Unregister(sh.hotkey)
		sh.hotkey = ""
	}
	if keys == "" {
		return nil
	}
	if err := sh.app.GlobalShortcut.Register(keys, func() {
		sh.b.Eng.StopAll()
		sh.b.Log.Info("stop all shortcut")
	}); err != nil {
		return err
	}
	sh.hotkey = keys
	return nil
}

func (sh *Shell) saveDialog(name string) (string, error) {
	return sh.app.Dialog.SaveFile().SetFilename(name).AddFilter("Cue files", "*.txt").PromptForSingleSelection()
}

func (sh *Shell) openDialog() (string, error) {
	return sh.app.Dialog.OpenFile().SetTitle("Import cues").AddFilter("Cue files", "*.txt").PromptForSingleSelection()
}
