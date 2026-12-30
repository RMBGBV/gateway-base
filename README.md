# Dusun DSGW-210 gateway

The shared base for products built on this gateway: connection, setup app, battery, light ring and Thread.
Products live in their own repos, see `docs/architecture.md`.

This is an independent project, not made or supported by Dusun. Installing it replaces the system on the gateway.
**You need your own copy of Dusun's Debian 12 system** (`DSGW-210-DB12-LUCI-RV1.0.7`, kernel 5.10.226), taken from your own unit.
It is not in this repo, and images built from it contain Dusun's software: do not share them.

- `gatewayd/` setup daemon (Go), its web page and the API contract (`api/openapi.yaml`)
- `image/` builds the system image, see `image/README.md`
- `app/` setup app (Flutter: iPhone, iPad, Android, macOS)
- `device/rootfs/` files we add to the gateway's system
- `secrets/` the setup key of development units, and `app.json` with all keys for the maintainer's app. Never commit. Each product keeps its own key in its own repo folder.
- `backups/` full copy of the original unit. Contains secrets, never commit or share.

## How setup works
1. Plug the gateway in. After about 20 seconds its ring pulses blue: setup is open until 5 minutes after power-on.
2. The app finds it over Bluetooth and connects. Traffic is encrypted with Noise NNpsk0 and the shared setup key; see `gatewayd/link.go`.
3. Whoever connected in time may finish, at most 15 minutes longer. "Finish setup" closes it at once.

The web page on port 8443 (Ethernet or Wi-Fi) follows the same window and needs the PIN.

| Ring | Meaning |
|---|---|
| white, breathing | starting |
| blue, pulsing | ready for setup |
| blue, steady | app connected |
| white light running round | "Light up this gateway" |
| bright green, 5 seconds | new connection works |
| chosen colour (dim green) | online |
| amber, slow | no internet |

## Develop
    cd gatewayd
    go test -race .
    go run . -demo -product testdata/product.json   # http://127.0.0.1:8088, PIN 12345678, simulated hardware

    cd app
    flutter run --dart-define=DEMO=true                               # with gatewayd -demo, no Bluetooth
    flutter run --dart-define-from-file=../secrets/app.json           # real gateways
    flutter test test                                                 # needs gatewayd -demo
    flutter test integration_test/flow_test.dart -d macos --dart-define=DEMO=true
    flutter test integration_test/radio_test.dart -d macos --dart-define-from-file=../secrets/app.json

iPhone and iPad builds are signed by RMBG BV (team 74VY4DT8P4).
`app/tool/testflight.sh <product folder>` builds one product's app, with only its key, for TestFlight. Name and ID come from the product's `app.xcconfig`, the icon from its `icon/icon.png`.
Icons are drawn in `icon/icon.svg`: `rsvg-convert -w 1024 -h 1024 icon.svg -o icon.png`. Apple refuses icons with transparency.
For longer setup while developing, start `gatewayd -setup-window 4h` through a drop-in in `/run/systemd/system/gatewayd.service.d`.

## Build for the gateway
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o dist/gatewayd .

Install as `/usr/local/bin/gatewayd`. State is in `/var/lib/gatewayd`: `config.json`, `setup-pin` (for the label), `tls.pem`, and `setup-key`, copied from `secrets/`.

## Battery
`gatewayd` owns the charger (BQ25895). It charges only from 0 to 45 C and disconnects an empty battery (below 10%) when unplugged.
Off is the default. When plugged in again, setup opens for 5 minutes, as after a restart.
The vendor's `battery_protector.sh` and `eventd` are not started. `eventd` ran a factory restore when the button was held for 15 seconds.

## Mobile network
The image dials 1NCE (`iot.1nce.net`). For another SIM change the APN in `device/rootfs/etc/NetworkManager/system-connections/lte.nmconnection`.

## Known gaps
- No security updates yet: automatic apt updates are off and there is no update system
- The setup key can be extracted from the app; whoever has it can configure any gateway within Bluetooth range during its window
- Running on battery alone and the cut-off below 10% are not tested on hardware
- Kernel has no QMI, MBIM or WireGuard; LTE uses PPP. Kernel 5.10 also leaves repeated Bluetooth advertisements empty; `ble_linux.go` works around it

## Licence
Apache 2.0, see `LICENSE`. Copyright 2026 RMBG BV.
