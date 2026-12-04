# Development

## Build and test

Needs Go (the version in `go.mod`) and git. Docker only for the image.

```sh
make upstream   # prusa-connect at PCL_VERSION into .upstream/
make test       # go vet, then every test with the race detector
make sim        # a simulated U1 on 127.0.0.1:7125
make server     # bin/prusa-connect-u1-minimal: the server with this driver, API only
make image      # a local image: prusa-connect-u1:<PCL_VERSION>-dev
```

Prusa Connect's driver SDK (`sdk/connectorapi`) has no published version, so
`go.mod` resolves it from a checkout of prusa-connect at `.upstream/`. `make
upstream` makes that checkout. To build against another release:

```sh
make upstream test PCL_VERSION=0.1.0-beta.3
```

The tests run Prusa's published conformance suite against the driver in both
directions, and the driver's own cases, all against the simulator in `u1sim/`.
No printer is needed.

## How a server gets the driver

A driver is compiled in. Prusa Connect's `cmd/compose-build` reads a build
file, generates a main package that imports the core and the modules the file
names, and builds one binary. `build.yaml` is that file for this driver. The
`Dockerfile` runs it and copies the binary over the one in the official image,
so the user, the read-only root filesystem and the health check stay the
official ones.

The published images are built by
[prusa-connect-u1](https://github.com/hanzov69/prusa-connect-u1), which runs
this repository's tests against each new Prusa Connect release and then this
`Dockerfile`.

To put the driver into your own build beside other drivers, add it to your
build file:

```yaml
adapters:
  - module: github.com/hanzov69/pcl-u1-driver
    path: /path/to/pcl-u1-driver
```

## Configuration

```yaml
core:
  connectors:
    u1:                       # the connector's name; routes are /connectors/u1/
      type: snapmaker-u1
      config:
        timeout: 10s          # one call to the printer. Default 10s
        state_file: /config/config.d/snapmaker-u1.json   # pairings; empty keeps them in memory
```

## The routes a printer dials

Mounted under `/connectors/<connector name>/`:

| route | does |
|---|---|
| `POST /register` | The printer names its serial, and gets a short code and a long claim |
| `GET /register?claim=` | `202` until a person approved the code, then the token, once |
| `GET /ws` | `Authorization: Bearer <token>`, upgraded to the tunnel |

The code is what a person compares and approves (Add a printer, or
`POST /api/v1/registrations/<code>/approve`). Only the claim, which never
leaves the printer, is traded for the token. The token is bound to the serial
it was approved for, and a tunnel whose Moonraker reports another serial is
closed. `state_file` holds SHA-256 digests, never a claim or a token.

The tunnel is Moonraker's own JSON-RPC, reversed: the printer opened the
websocket, and the driver is the one that calls. The relay on the printer
answers three calls of its own, which is how the driver reaches Moonraker's
HTTP side: `konnect.info`, `konnect.http.get` (thumbnails, under
`/server/files/` only) and `konnect.upload.begin` / `.end` / `.abort` with the
file as binary frames in between.

## Layout

| file | what it is |
|---|---|
| `u1.go` | The driver: registration, the model rows, identity, the address forms |
| `cover.go` | The top cover: the reading, the second model, the reconnect |
| `product.go` | `product_info`: factory serial and nozzles |
| `material.go` | `print_task_config`: filament and colour per head |
| `odometer.go` | The filament each head has fed, made from Klipper's per-print figure and the active head |
| `tools.go`, `telemetry.go`, `telemetry_u1.go`, `buildvolume.go` | The state tree |
| `filament.go` | Loading and unloading, through the firmware's own feeder command |
| `verbs.go`, `states.go`, `controls.go` | The commands, the states that accept them, and what a printer must have for each |
| `files.go`, `transfer.go` | The storage, and sending a file (HTTP, or down the tunnel) |
| `session.go`, `wire.go` | The websocket and JSON-RPC |
| `inbound.go`, `pairing.go` | The routes a printer dials, and pairing by code |
| `u1sim/`, `cmd/u1-sim` | The simulated U1 |
| `build.yaml`, `build.minimal.yaml`, `Dockerfile` | Building a server with the driver |

## Releasing

Tag a version (`v0.2.0`). The image repository picks up the newest tag at its
next scheduled run and builds images for it; run its workflow by hand to build
at once.
