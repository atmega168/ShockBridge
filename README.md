# ShockBridge

Local bridge app that plays timed cues on PiShock and OpenShock devices, with per-device limits and a dose budget. Runs in the tray or headless.

**Status:** early development. This build is headless. It drives OpenShock and PiShock devices over their cloud HTTP APIs, and mock devices for testing.

## Run

Go 1.27 or later.

```sh
go run ./cmd/shockbridge -mock 2 -v
```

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

Devices come from `settings.json` in the user config folder (`-settings` to use another file). Keys are not in this file: each account's key lives in the system keyring.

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
| `cmd/shockbridge` | Entry point (headless for now) |
| `internal/control` | Control API line parser and reply formatting |
| `internal/cue` | Cue parser and compiler to timed events on the 50 ms grid |
| `internal/engine` | Cue library, slots, devices, groups, value pipeline, dose budget, playback |
| `internal/device` | Driver interface; `openshock` and `pishock` cloud HTTP drivers; `mock` records commands |
| `internal/config` | Settings file: accounts, devices, groups |
| `internal/secrets` | System keyring, with an environment fallback |
| `internal/server` | Local WebSocket server for the control API |
| `internal/shell` | Boundary between the core and any GUI; `Headless` shell |

The core never imports a GUI toolkit. GUIs implement `shell.Shell` and talk to the core through `shell.Bridge`.

## Not done yet

- PiShock broker and OpenShock Live Control (WebSocket), serial drivers
- Desktop shell (Wails), start at login
- Layer overlap (`O2`), dose persistence across restarts, `BS`/`BL`/`BQ`
