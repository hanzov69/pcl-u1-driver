# Pair by code

The printer dials the server, shows a short code, and you approve that code in
the Prusa Connect web app. This uses the
[konnect](https://github.com/hanzov69/konnect) plugin on the printer, version
**0.4.0 or newer**, with its `u1` backend.

> [!IMPORTANT]
> konnect is not in a released extended firmware yet. It is proposed in
> [pull request #858](https://github.com/paxx12-snapmaker-u1/SnapmakerU1-Extended-Firmware/pull/858).
> Until that is merged and released, pairing by code means building the
> firmware from that branch, as
> [konnect's U1 guide](https://github.com/hanzov69/konnect/blob/u1-konnect/contrib/u1/README.md)
> describes. If you would rather not, [add the printer by address](add-by-address.md):
> it needs nothing on the printer and gives the same result.

You need:

- [Prusa Connect with the driver](server.md), running, with the `u1` connector
  in its `config.yaml`.
- A U1 on the
  [paxx12 extended firmware](https://github.com/paxx12-snapmaker-u1/SnapmakerU1-Extended-Firmware),
  with SSH access.
- The address your printers use to reach the server, for example
  `192.168.1.50` and port `8080`.

## 1. Point konnect at your server

Over SSH on the printer, set the server and choose the `u1` backend. (Run
these in an interactive SSH session. A command passed on the `ssh` command
line does not get the firmware's tools on its `PATH`.)

```sh
CFG=/home/lava/printer_data/config/extended/extended2.cfg
extended-config.py add $CFG konnect pcl_host 192.168.1.50
extended-config.py add $CFG konnect pcl_port 8080
extended-config.py add $CFG konnect backend u1
```

If your server uses HTTPS, also set `konnect pcl_tls true`. If you named the
connector something other than `u1` in the server's `config.yaml`, set
`konnect pcl_connector <name>` to match.

## 2. Turn konnect on

konnect installs on demand, the way the firmware's other cloud providers do.
On a firmware that includes it (see the note at the top):

```sh
extended-pkg konnect download
extended-config.py add $CFG remote_access cloud konnect
/etc/init.d/S99cloud restart
```

Or choose **Konnect** under *Remote Access → Cloud Access* in the firmware's
configuration page.

If konnect was already running, restart it instead:
`/etc/init.d/S98konnect restart`.

## 3. Read the code

Open `http://<printer>/konnect/` in a browser. The page shows the server it is
talking to and an eight-character code.

The page can also change the server: type an address, or upload the
`prusa_printer_settings.ini` file that Prusa Connect's Add a printer page
generates. Only the server's address is read from that file. Choosing a
server this way, or by hand, drops any existing pairing: the printer shows a
new code to approve.

## 4. Approve it on the server

In Prusa Connect, open **Add a printer**. The waiting printer is listed with
the same code. Check the code matches what the printer shows, and approve it.

Within a few seconds the printer appears in your fleet as a Snapmaker U1.

The code is not a secret. It only lets a person match what the printer shows
with what the server lists. The printer holds a separate long key that is
never displayed, and trades it for its token once you approve.

## What is stored, and where

- On the printer: the pairing, in
  `/home/lava/printer_data/config/.konnect-u1.json`, readable only by its
  owner.
- On the server: a fingerprint of each pairing in the `state_file` you set in
  `config.yaml`. It holds no key and no token. Without `state_file`, every
  printer has to pair again after the server restarts.

A pairing is bound to the printer's factory serial. A token copied to another
machine is refused.

## Unpair

Remove the printer in Prusa Connect, and its pairing ends: the connection is
closed, and within seconds the printer shows a new code, ready to be paired
again. A printer paired again after being removed is a new entry in the fleet;
the old entry keeps its print history.

On the printer, the konnect page has an **Unpair** button that forgets the
pairing there. The printer goes offline on the server and shows a new code.
Approving it brings back the same entry.

## After the server restarts or moves

The printer reconnects by itself, about five seconds after the server is back.
If the server's address changes, give konnect the new one on its page or with
`extended-config.py` as in step 1. The pairing is for the old address, so the
printer asks for a new code.
