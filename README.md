# Snapmaker U1 driver for Prusa Connect

A printer driver that puts a **Snapmaker U1** on a self-hosted
[Prusa Connect](https://github.com/prusa3d/prusa-connect) server as itself: a
Snapmaker U1 with four heads, its own picture, its files and its chamber. Not
a generic Klipper machine, and not a U1 pretending to be a Prusa XL.

![A U1 without and with its top cover](docs/img/models.png)

> [!NOTE]
> This is a community project. It is not made or supported by Prusa Research
> or by Snapmaker. Prusa Connect is in public beta, and its driver SDK can
> change from one release to the next.

## What you get

| | |
|---|---|
| The printer | Vendor Snapmaker, model `U1`, the factory serial, one picture without the top cover and one with it |
| State | Idle, Ready, Busy, Printing, Paused, Finished, Stopped, Error |
| The print | File, progress, time printed, time left, filament used, how it ended, the objects on the bed |
| Heads | All four, which one is printing, nozzle temperature and target, nozzle size, fan speeds, filament type and colour, filament fed per head |
| Chamber | Temperature, chamber fan, light, and whether a top cover is connected |
| Files | The printer's files and folders with thumbnails and slicer details, kept up to date |
| Printing | Send a file from the server and start it, or start one already on the printer |
| Controls | Pause, resume, stop, temperatures, load and unload filament, home, jog, extrude, speed, flow, bed mesh, cancel one object, chamber fan and light, raw G-code |

[What works and what does not](docs/features.md) has the full list and the
limits.

## How it fits together

Prusa Connect compiles its drivers in. There is no plugin to drop into a
running server: you run a build of Prusa Connect that has this driver in it.
A ready-made image is published for every Prusa Connect release by
[prusa-connect-u1](https://github.com/hanzov69/prusa-connect-u1).

The printer then reaches the server one of two ways. Both give the same result
on the server.

| | The server dials the printer | The printer dials the server |
|---|---|---|
| On the printer | Nothing to install | The [konnect](https://github.com/hanzov69/konnect) plugin, version 0.4.0 or newer. It is not in a released firmware yet ([details](docs/pairing.md)) |
| Network | The server must reach the printer on port 7125 | The printer must reach the server. Works across subnets and NAT |
| Added by | One API call with the printer's address | A code shown by the printer, approved on the server's Add a printer page |
| Good for | A printer and server on one LAN | Anything else, and if you want pairing by code |

## Get started

1. **[Run Prusa Connect with the driver](docs/server.md).** Docker Compose,
   about five minutes.
2. **[Get the U1 ready](docs/printer-setup.md).** What the printer needs, and
   which of the two ways to choose.
3. Add the printer:
   - **[Pair by code](docs/pairing.md)** for a printer that dials the server.
   - **[Add by address](docs/add-by-address.md)** for a printer the server
     dials.
4. **[Add the printer's camera](docs/camera.md)**, if you want it.
5. **[Use it](docs/features.md)**, and see
   **[Troubleshooting](docs/troubleshooting.md)** when something is off.

To build the server or work on the driver yourself, see
[Development](docs/development.md).

## Status

Tested against Prusa Connect `0.1.0-beta.2` and a U1 on the paxx12 extended
firmware `2.0.0-paxx12-24`.

- The conformance suite Prusa publishes for drivers passes in both directions,
  together with this driver's own cases, against a simulated U1.
- On a real U1, through a live server: both ways of connecting, files,
  single- and two-colour prints from start to finish with pause, resume and
  stop, per-object cancel, every control on the list above, filament loading and unloading,
  the top cover, and a server restart mid-print. The record is in
  [`TESTING.md`](TESTING.md).
- **Not yet done on a real printer:** the failure cases (filament runout, a
  power cycle or a network drop during a print).

## Licence

This driver began as Prusa's Moonraker example driver
(`examples/adapters/moonraker` in Prusa Connect, created by Prusa Research
a.s.) and is released under the same terms: **OCL v1.1 + Micro v1 + NoSaaS v1
+ SWAtt v1**. See [`LICENSE`](LICENSE). In short, non-commercial use, copying
and changes are free, and what you pass on stays under the same licence and
says it is built on Prusa Connect by Prusa Research.

The pictures of the printer are Snapmaker's product images. Snapmaker and U1
are Snapmaker's names; Prusa and Prusa Connect are Prusa Research's.
