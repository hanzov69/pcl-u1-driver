# Get the U1 ready

## What the printer needs

The driver talks to the U1 through **Moonraker**, the API Klipper machines
serve on port 7125. Check it answers from the machine your server runs on,
with the printer's address in place of `<printer>`:

```bash
curl -s http://<printer>:7125/printer/info
```

A reply with `"state": "ready"` is all the driver needs.

This driver was built and tested on a U1 running the
[paxx12 extended firmware](https://github.com/paxx12-snapmaker-u1/SnapmakerU1-Extended-Firmware)
(`2.0.0-paxx12-24`). It has not been tried on Snapmaker's stock firmware. If
the `curl` above answers there, the server-dials way below should work, but
that is untested.

Give the printer a fixed address or a DNS name if the server dials it. A U1
takes its address from DHCP, and the server keeps the address you gave it.

## Choose how the printer connects

| | [Add by address](add-by-address.md) | [Pair by code](pairing.md) |
|---|---|---|
| Who opens the connection | The server, to the printer's port 7125 | The printer, to the server's port 8080 |
| Installed on the printer | Nothing | The konnect plugin, 0.4.0 or newer. Not in a released firmware yet: see [Pair by code](pairing.md) |
| Needs the extended firmware | No (untested without) | Yes |
| Added with | One API call | A code approved in the web app |
| Server and printer on different networks | Only if the server can reach the printer | Yes |
| Printer changes address | You update the address on the server | Nothing to do |

Both ways show the same printer with the same features. The server recognises
a U1 by its factory serial, so switching from one way to the other later does
not create a second printer, as long as you do not remove the printer from the
server in between. A printer that was removed and added again is a new entry.

**Use one way per printer, not both.** A printer that is paired and also
added by address is still one printer on the server, but its two connections
keep replacing each other and it flickers between online and offline.

**If in doubt, add by address.** It works today with nothing to install.
Pairing by code is for a printer the server cannot reach, or once konnect is
in the firmware you run.

## If the printer is already on your server through konnect

A U1 that registered through konnect's older `pcl` backend is listed as a
Prusa-style printer under the Prusa driver. Bringing it in through this driver
adds a second entry for the same machine. After you switch, remove the old
entry on the server.
