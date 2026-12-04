# The U1's camera

Prusa Connect keeps a camera as its own device, attached to a printer. A
driver cannot add one, so the U1's built-in camera is added once per printer,
on the server. It takes a minute.

## What the printer serves

On the paxx12 extended firmware, the chamber camera answers on the printer's
web port:

| | address |
|---|---|
| A still picture (JPEG) | `http://<printer>/webcam/snapshot.jpg` |
| A live view (MJPEG) | `http://<printer>/webcam/stream.mjpg` |

Check the first one in a browser before you go on. The server fetches these
itself, so it has to be able to reach the printer on port 80, also for a
printer that was paired by code. Give the printer a fixed address or a DNS
name.

This has not been tried on Snapmaker's stock firmware.

## Add it in the web app

Open the printer in Prusa Connect, go to its **Cameras** tab and add a camera
of the type **generic**:

- its snapshot address: `http://<printer>/webcam/snapshot.jpg`
- its stream address: `http://<printer>/webcam/stream.mjpg`

## Or with the API

With an [API token](add-by-address.md) and the printer's device id (it is in
the address bar when the printer's page is open):

```bash
curl -X PUT http://<server>:8080/api/v1/cameras/u1-cam \
  -H "Authorization: Bearer <token>" -H "Content-Type: application/json" \
  -H "If-None-Match: *" \
  -d '{"type": "generic",
       "config": {"printer": "<device id>",
                  "snapshot_url": "http://<printer>/webcam/snapshot.jpg",
                  "stream_url": "http://<printer>/webcam/stream.mjpg"}}'
```

`u1-cam` is the camera's name; choose one per printer. Check it:

```bash
curl -H "Authorization: Bearer <token>" -o test.jpg \
  http://<server>:8080/api/v1/cameras/u1-cam/snapshot
```

## What you get

- A still picture on the printer's page and on dashboards, refreshed at most
  every ten seconds.
- A live view on the Cameras tab. The server reads the stream only while
  somebody is watching.

A camera belongs to the printer entry it was added to. If you remove the
printer from the server and add it again, add the camera again too.

The firmware also mirrors the printer's touchscreen at
`http://<printer>/screen/snapshot`. It cannot be added as a camera: the
firmware serves that picture as PNG only, and the server's generic camera
takes JPEG only (it answers `CAMERA_UNREACHABLE`, and logs "the body does not
start with a JPEG marker"). Tried on Prusa Connect 0.1.0-beta.3.
