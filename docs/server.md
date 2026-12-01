# Run Prusa Connect with the U1 driver

Prusa Connect compiles its printer drivers in, so the official image cannot
load this one. You run an image that is the official one with the driver
added: [`ghcr.io/hanzov69/prusa-connect-u1`](https://github.com/hanzov69/prusa-connect-u1).
It is built automatically for every Prusa Connect release, for `linux/amd64`
and `linux/arm64` (a 64-bit Raspberry Pi is `arm64`). Everything else about it
is the official image: the same web app, the same Prusa printer support, the
same volumes and settings.

If you already run Prusa Connect in Docker, skip to
[Move an existing server](#move-an-existing-server).

## A new server with Docker Compose

You need Docker with Compose, on a machine your printers can reach.

1. Make a folder and download the configuration file of the Prusa Connect
   release you are installing:

   ```bash
   mkdir prusa-connect && cd prusa-connect
   curl -fLO https://github.com/prusa3d/prusa-connect/releases/download/v0.1.0-beta.2/config.yaml
   ```

2. Open `config.yaml` and find the line `core:`. Add the `connectors` block
   under it, indented by two spaces:

   ```yaml
   core:
     connectors:
       # Prusa printers. Leave this out and they stop connecting: writing a
       # connectors block replaces the built-in default.
       xbuddy:
         type: xbuddy
       # Snapmaker U1.
       u1:
         type: snapmaker-u1
         config:
           # Pairings of printers that dial in, kept across restarts.
           state_file: /config/config.d/snapmaker-u1.json
   ```

   The file already has a commented-out `# connectors:` example a little
   further down. Leave it as it is.

3. Save this beside it as `compose.yaml`. It is Prusa's own example with the
   image changed:

   ```yaml
   services:
     prusa-connect:
       # An exact version. Change it here to upgrade.
       image: ghcr.io/hanzov69/prusa-connect-u1:0.1.0-beta.2-u1
       container_name: prusa_connect
       restart: unless-stopped
       ports:
         # The browser, the API and the printers.
         - "8080:8080"
       volumes:
         - ./config.yaml:/config/config.yaml:ro
         # The database and the settings the server writes.
         - prusa_connect_config:/config/config.d
         # The uploaded print files.
         - prusa_connect_storage:/storage
         - prusa_connect_data:/data
         - prusa_connect_files:/files
         # Large uploads pass through /tmp.
         - prusa_connect_tmp:/tmp
       read_only: true
       cap_drop: [ALL]
       security_opt: [no-new-privileges:true]

   volumes:
     prusa_connect_config:
       name: prusa-connect_prusa_connect_config
     prusa_connect_storage:
       name: prusa-connect_prusa_connect_storage
     prusa_connect_data:
       name: prusa-connect_prusa_connect_data
     prusa_connect_files:
       name: prusa-connect_prusa_connect_files
     prusa_connect_tmp:
       name: prusa-connect_prusa_connect_tmp
   ```

4. Start it and open `http://<this machine>:8080/`:

   ```bash
   docker compose up -d
   ```

   The first page is Prusa Connect's setup wizard. It asks how people sign in
   and how printers join. Prusa's
   [install guide](https://github.com/prusa3d/prusa-connect/blob/main/docs/src/content/docs/install-from-a-release.md)
   explains each question.

## Check the driver is there

The server reports a version ending in `+u1`, and its log says it mounted the
`u1` connector:

```bash
docker compose exec prusa-connect /prusa_connect --version
docker compose logs prusa-connect | grep "connector mounted"
```

The second command prints a line for `xbuddy` and one for `u1` whose type ends
in `snapmaker-u1`. Once you have been through the setup wizard, the two U1
models are also listed by the API:

```bash
curl -s http://localhost:8080/api/v1/vocabularies/device-models | grep -o '"Snapmaker U1[^"]*"'
```

If the server does not start and its log names `snapmaker-u1` as a type it
does not know, the container is running the official image, not this one.

## Move an existing server

Two changes, made together:

1. In `compose.yaml` (or your Kubernetes manifest), change the image from
   `ghcr.io/prusa3d/prusa-connect:<version>` to
   `ghcr.io/hanzov69/prusa-connect-u1:<version>-u1`, keeping the same version.
2. Add the `connectors` block from step 2 above to your `config.yaml`. Keep
   the `xbuddy` entry, or your Prusa printers stop connecting.

Then restart. Your data, accounts and printers are untouched: the volumes and
the database are the same.

On Kubernetes, `state_file` has to be on a volume that persists. The path in
the example is on the same volume as the server's own database.

## Image tags

| tag | what it is |
|---|---|
| `0.1.0-beta.2-u1-0.1.1` | Prusa Connect 0.1.0-beta.2 with driver 0.1.1. It never moves |
| `0.1.0-beta.2-u1` | Prusa Connect 0.1.0-beta.2 with the newest driver |
| `latest` | The newest Prusa Connect release with the newest driver |

Name a Prusa Connect version, as Prusa recommends for its own image, so the
server changes only when you change it. Prusa Connect is in beta: back up
before you upgrade, and read Prusa's
[upgrade notes](https://github.com/prusa3d/prusa-connect/blob/main/docs/src/content/docs/upgrade-back-up-and-uninstall.md).

A new Prusa Connect release gets its image within a few hours. If Prusa
changed the driver SDK in that release, the build fails until the driver is
updated, and no image appears for it: check
[the build runs](https://github.com/hanzov69/prusa-connect-u1/actions).

## Without Docker

Prusa also ships Prusa Connect as a single binary. There is no prebuilt binary
with this driver; [Development](development.md) shows how to build one.

Next: [get the U1 ready](printer-setup.md).
