# Add by address

The server opens the connection to the printer's Moonraker. Nothing is
installed on the printer.

You need [Prusa Connect with the driver](server.md) running with the `u1`
connector in its `config.yaml`, and a printer whose port 7125 the server can
reach ([check it](printer-setup.md#what-the-printer-needs)).

Prusa Connect's web app has no form for this yet: its Add a printer page only
handles printers that dial the server. A printer the server dials is added
with one API call.

## 1. Make an API token

In the web app, open **Settings → API credentials** and create a token. Copy
it.

## 2. Add the printer

Replace the server address, the token and the printer's address:

```bash
curl -X PUT http://<server>:8080/api/v1/connector-endpoints/u1-workshop \
  -H "Authorization: Bearer <token>" \
  -H "If-None-Match: *" \
  -H "Content-Type: application/json" \
  -d '{"connector": "u1", "address": "<printer>", "enabled": true}'
```

- `u1-workshop` is a name you choose for this entry. Use a different one for
  each printer.
- `"connector": "u1"` is the name of the connector in your `config.yaml`.
- `address` is a host name or an IP address. The port defaults to 7125 and the
  path to `/websocket`; write `host:port` or a full `ws://` or `wss://` URL to
  change them.

The printer appears in your fleet within a few seconds.

## Change or remove it

Remove the entry:

```bash
curl -X DELETE http://<server>:8080/api/v1/connector-endpoints/u1-workshop \
  -H "Authorization: Bearer <token>"
```

The server stops dialling. The printer stays in your fleet, offline, until you
remove it in the web app.

To change the address, remove the entry and add it again with the new one. The
server knows the printer by its serial, so it comes back as the same printer.
(The API can also replace an entry in place; that needs the entry's current
`ETag` in an `If-Match` header. See Prusa's
[API reference](https://github.com/prusa3d/prusa-connect/blob/main/docs/src/content/docs/reference/api/resources.md#put-connector-endpoint).)

## Things to know

- **Moonraker API keys are not sent.** The printer has to accept the server's
  address without a key. Moonraker's `trusted_clients` setting covers this on
  a home network.
- **The address is fixed on the server.** If the printer's address changes,
  update the entry. A DHCP reservation or a DNS name avoids that.
- **Optional overrides.** An `"options"` object with `vendor`, `model`,
  `serial` or `unit_uid` replaces what the printer reports. A U1 needs none of
  them. Setting `model` switches off the automatic
  [top cover model](features.md#top-cover).
