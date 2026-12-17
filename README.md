# ShockBridge

Local bridge app that plays timed cues on PiShock and OpenShock devices, with per-device limits and a dose budget. Runs in the tray or headless.

**Status:** early development. Drives OpenShock and PiShock devices over their cloud HTTP APIs, plus mock devices for testing.

## Download

Builds for Windows, macOS and Linux are attached to each [release](https://github.com/atmega168/ShockBridge/releases), and every push to `main` uploads them as artifacts of the [build workflow](https://github.com/atmega168/ShockBridge/actions/workflows/build.yml). Each download has two programs:

| File | What it is |
| --- | --- |
| `shockbridge` / `ShockBridge.app` | Desktop app: window and tray icon |
| `shockbridge-headless` | No window or tray; serves the control API only. Use it on servers, or to see log output on Windows. |

Builds are not signed yet:

- **Windows:** SmartScreen warns on first start. Choose *More info*, then *Run anyway*.
- **macOS:** after unzipping, run `xattr -dr com.apple.quarantine ShockBridge.app shockbridge-headless`, or right-click the app and choose *Open*.
- **Linux:** the desktop app needs GTK 4 and WebKitGTK 6.0 (`sudo apt install libgtk-4-1 libwebkitgtk-6.0-4` on Ubuntu 24.04 or later). GNOME needs the AppIndicator extension to show the tray icon. The headless build has no dependencies.

## Run

```sh
shockbridge                 # desktop app
shockbridge -minimized      # start hidden in the tray (start at sign-in uses this)
shockbridge -headless       # no GUI (also: shockbridge-headless)
shockbridge -mock 2         # add two test devices that only log what they would do
shockbridge -arm all        # arm devices at start (or a list: -arm 1,2); otherwise all start disarmed
```

Other flags: `-settings <file>`, `-listen 127.0.0.1:47170`, `-set-secret account:<id>`, `-v`.

From source (Go 1.27 or later; on Linux install `libgtk-4-dev libwebkitgtk-6.0-dev` first):

```sh
go run ./cmd/shockbridge -mock 2
go build -tags headless ./cmd/shockbridge      # headless-only binary, no GUI libraries needed
```

Only one copy of the desktop app runs at a time; starting it again opens the existing window. Closing the window keeps the app running in the tray. The tray menu has Open, Stop all, Pause all, Start at sign-in and Quit.

The control API listens on `ws://127.0.0.1:47170`. Each WebSocket text message is one line; every line gets one `ok` or `err` reply, and `ev` lines arrive in between.

Playback belongs to the client that started it and runs only while that client keeps talking: any line, or `BK`, resets a 1000 ms watchdog (`BW T<ms>` changes it). When the watchdog expires the client's playback stops with `ev timeout`; disconnecting stops it too. `L0` repeats a slot until `PS`, `XX`, the watchdog or the device's max cue length stops it. A cue can carry a default loop count (`CW ... L0`), which a slot copies when loaded.

```text
> BH W"Test console" N1
< ok N1 name:ShockBridge version:0.1.0 proto:1 client:1
> DA D1 E1
< ok
> CW C"hit" B"S30 ~ S30 [S50 S50]"
< ok period:1
> SL S1 C"hit" V80
< ok
> PV S1 D1 L2
< ok dose:55.0 free:100.0 fits:1
> PL S1 D1
< ok
< ev start S1 C"hit" D1
< ev end S1 C"hit" D1
```

## Settings

The desktop app edits everything below from its window. Settings live in `settings.json` in the user config folder (`-settings` to use another file); the cue library is `cues.txt` next to it. Keys are not in this file: each account's key lives in the system keyring.

```json
{
  "accounts": [
    {"id": "home", "name": "Home", "service": "openshock"},
    {"id": "ps", "name": "PiShock", "service": "pishock"}
  ],
  "devices": [
    {"num": 1, "name": "Arm", "service": "openshock", "comm": "http", "account": "home",
     "shocker_id": "<shocker uuid>", "cap_shock": 60, "cap_vibrate": 100, "dose_budget": 60, "cooldown_rate": 1},
    {"num": 2, "name": "Thigh", "service": "pishock", "comm": "http", "account": "ps",
     "shocker_id": "<shocker id>", "cap_shock": 40, "cap_vibrate": 100, "dose_budget": 60, "cooldown_rate": 1}
  ],
  "groups": [{"name": "all", "devices": [1, 2]}]
}
```

Store a key (read from stdin):

```sh
shockbridge -set-secret account:home
```

Without a keyring (headless Linux), set `SHOCKBRIDGE_SECRET_ACCOUNT_HOME` instead.

## Layout

| Package | Does |
| --- | --- |
| `cmd/shockbridge` | Entry point; `-headless` flag, `headless` build tag |
| `internal/bridge` | Wires settings, keyring, engine and server; the API every GUI uses |
| `internal/app` | Wails desktop shell: window, tray, start at sign-in, Stop all shortcut, page in `frontend/` |
| `internal/control` | Control API line parser and reply formatting |
| `internal/cue` | Cue parser and compiler to timed events on the 50 ms grid |
| `internal/engine` | Cue library, slots, devices, groups, value pipeline, dose budget, playback |
| `internal/device` | Driver interface; `openshock` and `pishock` cloud HTTP drivers; `mock` records commands |
| `internal/config` | Settings file: accounts, devices, groups |
| `internal/secrets` | System keyring, with an environment fallback |
| `internal/server` | Local WebSocket server for the control API |

Only `internal/app` imports Wails. Another toolkit can replace it by talking to `internal/bridge` the same way.

## Not done yet

- PiShock broker and OpenShock Live Control (WebSocket), serial drivers
- Device group play-on modes (random member) and intensity scale
- Layer overlap (`O2`), dose persistence across restarts, `BS`/`BL`/`BQ`
