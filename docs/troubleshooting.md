# Troubleshooting

## The server will not start, and the log names `snapmaker-u1`

The `config.yaml` declares a connector of type `snapmaker-u1`, and the
container runs the official Prusa Connect image, which has no such driver.
Use `ghcr.io/hanzov69/prusa-connect-u1`. See [the server guide](server.md).

## The Prusa printers disappeared after I added the driver

A `connectors:` block in `config.yaml` replaces the built-in default. Declare
the Prusa driver in it as well, then restart:

```yaml
core:
  connectors:
    xbuddy:
      type: xbuddy
    u1:
      type: snapmaker-u1
```

## The server refuses to start over a key in `config.yaml`

Prusa Connect refuses a key it does not read, and names the key and the line.
Check the indentation: `connectors` sits under `core:`, two spaces in.

## Add a printer has no Snapmaker option

It has none, and does not need one. That page handles printers that dial the
server. A U1 paired by code appears there as a waiting registration with its
code. A U1 the server dials is [added with an API call](add-by-address.md).

## A printer added by address never appears

- From the machine the server runs on, check the printer answers:
  `curl -s http://<printer>:7125/printer/info`. In Docker, the container has
  to reach the printer's network too.
- A `201` from the API call says the entry was stored, not that a printer
  answered.
- If Moonraker answers `Unauthorized`, add the server's address to
  `trusted_clients` in the printer's `moonraker.conf`. The driver sends no API
  key.
- The server's log names each failed dial and why.

## The konnect page shows no code

- konnect has to be version 0.4.0 or newer with `backend = u1`. The page of
  the older backend looks different and asks for a printer type.
- The page shows the error of the last attempt. "Connection refused" means the
  server address or port is wrong, or the server is down.
- A `404` from the server means it has no connector with the name konnect uses.
  The default is `u1`; set `pcl_connector` if you named yours differently.
- konnect's log is `/home/lava/printer_data/logs/konnect.log`.

## The code never shows on Add a printer

A code is good for 30 minutes. After that the printer asks for a new one;
reload both pages and compare again.

## The printer has to pair again after every server restart

Set `state_file` for the connector in `config.yaml`, on a path that survives a
restart. See [the server guide](server.md).

## One printer is listed twice

It was registered before through konnect's older `pcl` backend, which made a
Prusa-style entry. Remove that entry on the server.

## A printer keeps going offline and coming back every few seconds

It is connected both ways at once: paired through konnect, and added by
address. Each new connection replaces the other. Keep one: remove the
[address entry](add-by-address.md#change-or-remove-it), or turn konnect off on
the printer.

## The printer went offline for a few seconds by itself

The top cover's cable was plugged in or pulled out. The driver reconnects the
printer so that its name and picture follow. See
[Top cover](features.md#top-cover).

## "No capability profile covered this model and firmware"

Harmless, and expected with any community driver. See
[What it does not do](features.md#what-it-does-not-do).

## Sending a file fails for a printer that dials in

Sending needs konnect 0.4.0 or newer on the printer. Older versions can do
everything else.

## Reporting a problem

Open an issue with the Prusa Connect version, the image tag, the printer's
firmware version, how the printer connects (dialled or paired), and the lines
of the server's log around the problem. Leave tokens out.
