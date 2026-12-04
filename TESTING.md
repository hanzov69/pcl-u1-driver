# Real-hardware test checklist

What has not been done on a real printer or from the published artifacts yet.
Tick an item when it passes; note what happened when it does not, and which
doc page it affects.

Already confirmed on hardware: pairing by code, a pairing surviving a server
restart, identity, heads, chamber, fans, file list with thumbnails over the
API, top cover plug/unplug changing model and picture, the server running from
the published image.

## 1. Install paths (docs/server.md, printer-setup.md, pairing.md, add-by-address.md)

- [x] 1.1 Fresh server from `docs/server.md` on a clean machine with Docker Compose: config download, connectors block, `compose.yaml`, the "check the driver is there" commands. Done 2026-11-30 on Docker Desktop (arm64) with the published image, up and healthy in 25 s. Found: the API check answers 503 until the wizard is done; `docs/server.md` now checks the log first. The wizard itself was not walked through in a browser
- [x] 1.2 The arm64 image starts on an arm64 host. Done 2026-11-30: the run in 1.1 was the arm64 variant (Docker Desktop on Apple Silicon). Not tried on a Raspberry Pi
- [x] 1.3 `extended-pkg konnect download` installs konnect 0.4.0 from the pinned release on a U1. Done 2026-12-01 on `u1.lan` (2.0.0-paxx12-24), with the seven files of PR #858 at 82caafd copied onto the stock firmware (stock S99cloud and the two firmware-config yamls backed up in /oem/konnect-pr-backup). Checksum verified, venv built, 80 s. The PR's changes to the three stock files apply to this firmware with no other difference. Not done: choosing Konnect in the firmware-config web page
- [x] 1.4 Pair a printer that was never paired (`u1.lan`) following `docs/pairing.md`. Done 2026-12-01: code shown on the page and in the log, same code listed by the server, approved through the API, connected in under 12 s as U1 Top Cover; state, 31 capabilities, storage, 26 files, file details and a thumbnail byte-identical to the dialled one, all through the tunnel. Found: `extended-config.py`/`extended-pkg` are not on PATH for a non-interactive ssh command (doc note added). Not done: approving by clicking on the Add a printer page (it was done that way for u1-2 earlier)
- [x] 1.5 On the konnect page, set the server from `prusa_printer_settings.ini`. Done 2026-12-01 with a file in the exact format the Add a printer page writes (it carries no token in 0.1.0-beta.2), through the page's own two requests. Parsed, applied, pairing dropped, new code, approved, same device id. Not done: clicking it in a browser
- [x] 1.6 Unpair from the konnect page, then pair again. Done 2026-12-01: printer offline on the server, new code, approved, same device id
- [x] 1.7 Remove a paired printer in Prusa Connect. Done 2026-12-01: tunnel closed, konnect logged that its token is no longer accepted and showed a new code within seconds; approving it made a new device id (Prusa Connect never revives a removed device)
- [x] 1.8 Add a printer by address with an API token (`docs/add-by-address.md`), then delete the entry. Done 2026-12-01 with `u1.lan` on the live server: arrived in 8 s as U1 Top Cover with its factory serial, 4 heads, chamber, top cover true, 270 mm volume, storage with free space, 26 files, a file's slicer details and 300×300 thumbnail; same 31 capabilities as the paired u1-2. Found and fixed in the doc: DELETE needs `If-Match` with the entry's version (428 without). Found, upstream behaviour: deleting the entry stops redialling but leaves the open session connected; removing the device closes it. Doc now says so
- [x] 1.9 Same printer added by address while paired stays one device. Done 2026-12-01: one device id, but the two sessions replace each other (8 admissions in 50 s) until the address entry is removed. Documented as "use one way per printer"

## 2. What the pages show

- [ ] 2.1 Files tab in the web app: folders, files, thumbnails, slicer details
- [x] 2.2 A file added to the printer appears without a refresh. Partly, 2026-12-01: a folder and file made through the server were in the next listing. A file sent to `u1.lan` from the slicer (`Cube_PLA_19m46s.gcode`) was in PCL's listing with no action on the server. Not done: watching it arrive in the web app
- [x] 2.3 Heads with filament loaded: type and colour match the printer's screen. Done 2026-12-01 on `u1.lan`: head 3's tagged black PLA shows as PLA `#161616`. Head 1 held untagged filament, reported by the printer as present with type NONE and shown by PCL as empty; after the firmware's `SET_PRINT_FILAMENT_CONFIG` (sent as raw G-code) it shows as PLA `#ff7a00` on the printer and in PCL. v0.1.4 puts that into the Load command (`filament`, `color`, `tool`); the command itself has run on the simulator only
- [x] 2.4 Nozzle size per head matches what is fitted. Done 2026-12-01 on `u1.lan`: PCL shows 0.4 mm on all four heads, which is what the printer reports for each
- [x] 2.5 Chamber temperature, chamber fan and light readings match the printer. Done 2026-12-01 on `u1.lan`: chamber 26 °C, fan 0 rpm, light 100 % in PCL and on the printer at the same moment; fan and light changes were followed in 4.8 and 4.9
- [x] 2.6 With the top cover: second chamber fan reading moves when the recirculation fan runs. Done 2026-12-01 on `u1.lan`: recirculation fan at 40 % read 3497 rpm on the printer and as the second chamber fan in PCL, then 0
- [ ] 2.7 History tab fills in (charts, events, commands, transfers)

## 3. Printing

- [x] 3.1 Start a file that is already on the printer. Done 2026-12-01 on `u1.lan` with `swatch_PLA_23m29s.gcode` (head 3, black PLA, 23 min), started through PCL's print route
- [x] 3.2 Send a file from the server's storage and start it, printer paired through konnect. Done 2026-12-01 on `u1.lan` as a dry run: a file of two 15 s dwells (no motion, heat or filament) sent and started by one call to PCL's print route; Ready → Printing → Finished, progress 50 then 100, outcome finished. Earlier the same day an 840 KB file was sent in 2.2 s, byte-identical, and a duplicate name refused. Still to do with a real print: 3.4 onward
- [ ] 3.3 Same, printer added by address
- [x] 3.4 Progress, time printed and time left through a whole print. Done 2026-12-01 on `u1.lan` with `swatch_PLA_23m29s.gcode` (head 3, black PLA, 23 min): progress followed the printer's, time printed is Klipper's print time (it starts when extrusion does, so the 2 min 45 s of heating and levelling before it read 0), time left counted down from the slicer's 23 min 29 s and reached 0 at the end. Found: after a session began mid-print the slicer's time was not re-read and time left wandered by about 30 s (fixed in v0.1.7; retested on v0.1.8 with a server restart at 4 min into the cube print: time left stayed the slicer's estimate less the time printed, same job id); during a pause the printer's own progress reading dropped to 1 % and came back
- [x] 3.5 Pause, resume. Done 2026-12-01 on `u1.lan` with `swatch_PLA_23m29s.gcode` (head 3, black PLA, 23 min): Paused within 10 s with the head parked and the nozzle cooling to 40 °C; resumed after reheating. Found and fixed in v0.1.6: resume takes about 25 s on the printer, and PCL reported the request as timed out although the print resumed. Retested on v0.1.6: resume answered as accepted after 10 s and the print resumed
- [x] 3.6 Stop. Done 2026-12-01 on `u1.lan`: stopped at 6 %; Stopped with outcome cancelled within 17 s, bed and nozzle switched off, bed lowered, and the job in the history as STOPPED with its start and end
- [x] 3.7 A finished print. Done 2026-12-01 on `u1.lan` with `swatch_PLA_23m29s.gcode` (head 3, black PLA, 23 min): Finished, 100 %, remaining 0, outcome finished, heaters off, and an entry in the device's job history with its start and end. Not looked at in the web app
- [x] 3.8 Objects of the print are listed; cancel one, restore one. Done 2026-12-01 on `u1.lan` with `Cube_PLA_19m46s.gcode` (two cubes, sliced with object labels): both listed from the start of the print; cancelling the second showed it cancelled in PCL and excluded on the printer within 6 s, and restoring it cleared both
- [x] 3.9 Set ready / cancel ready; Ready clears when a print starts. Done 2026-12-01: IDLE → READY → IDLE, and READY → PRINTING on the dry run. Set idle after a finished print returns it to IDLE
- [ ] 3.10 Top cover plugged or unplugged during a print: no reconnect until the print ends
- [x] 3.11 A multi-colour print: the active head follows the tool changes. Done 2026-12-01 on `u1.lan` with `Cube_PLA_19m46s.gcode` (black and orange PLA, a tool change every layer): PCL's active head matched the printer's in all 110 samples taken 5 s apart. Found and fixed in v0.1.8: the file wants black as its first filament and orange as its second, the printer held orange on head 1 and black on head 3, and a print started from PCL did not set the printer's filament-to-head table as its screen does, so the second filament would have gone to an empty head. The driver now matches each filament to a loaded head by type and colour (`docs/features.md`). With v0.1.8 the printer was given T0 to head 3 and T1 to head 1, preheated and primed both, and PCL shows the same table
- [ ] 3.12 Filament fed per head. Before a two-colour print, read `/tools/<head>/odometer_e` and `/tools/<head>/odometer_id` for all four heads (each head has both, an unused head reads 0). Print a two-colour file with the server connected throughout. After it: each used head's increase is the slicer's figure for that filament (the `filament used [mm]` line of the G-code, one number per filament) to within a few millimetres plus a fraction of a millimetre per tool change; the unused heads did not move; the four increases add up to the print's `/job/filament_used_mm`; the ids did not change. Also to note: whether the readings ever stall or jump at a tool change (the driver assumes the firmware updates `toolhead.extruder` and `print_stats.filament_used` as stock Klipper does), and that a second print continues from the first one's readings. Built and run on the simulator only
- [ ] 3.13 Odometers across a reconnect. Restart the server during a print: every head reads 0 under a new `odometer_id` afterwards, and counts on from there

## 4. Controls, printer idle

- [x] 4.1 Nozzle temperature, each of the four heads. Done 2026-12-01 on `u1.lan` through PCL (paired via konnect): each set to 60 °C by its own `tool` number, reached, read back in PCL, then off
- [x] 4.2 Bed temperature. Done 2026-12-01 on `u1.lan` through PCL (paired via konnect): 40 °C set and read back, then off
- [x] 4.3 Home. Done 2026-12-01 on `u1.lan` through PCL (paired via konnect): all axes, about 50 s. The command answers after 10 s as accepted, which is the driver's rule for a script that outlasts its timeout. Found: PCL shows Idle throughout; the driver has no Busy state for homing or calibrating
- [x] 4.4 Jog X, Y, Z. Done 2026-12-01 on `u1.lan` through PCL (paired via konnect): X +10, Y −10, both back in one move, Z +5 and −5, position exact after each. The web app sends distances, which is what the driver expects
- [x] 4.5 Extrude. Done 2026-12-01 on `u1.lan`: head 3 heated to 215 °C, 10 mm extruded (the printer's E position moved by exactly 10), heater off
- [x] 4.6 Disable motors. Done 2026-12-01 on `u1.lan` through PCL (paired via konnect): steppers off, axes un-homed
- [x] 4.7 Speed and flow. Done 2026-12-01 on `u1.lan` through PCL (paired via konnect): 80 % and 95 % read back from the printer and PCL, then 100 %
- [x] 4.8 Chamber fan. Done 2026-12-01 on `u1.lan` through PCL (paired via konnect): 30 % gave 1230 rpm on the printer and in PCL, then off
- [x] 4.9 Chamber light. Done 2026-12-01: 40 % read back from the printer as white 0.4, then off
- [x] 4.10 Bed mesh calibration. Done 2026-12-01 on `u1.lan` through PCL (paired via konnect), 12 minutes. Found and fixed in v0.1.2: on an un-homed printer the macro failed with "Must home Z axis first" (reported to PCL as the printer's reason, correctly) but left the bed heating at 55 °C; and a successful run also leaves the bed on. The driver now homes first and switches the bed off after. The fixed command itself has only run as the equivalent raw G-code, not yet as the button
- [x] 4.11 Raw G-code. Done 2026-12-01 with `M115` only (accepted). A command the printer has no means for (`load_filament`) is refused by the server with CAPABILITY_NOT_SUPPORTED
- [x] 4.12 Create a folder, delete a file, delete a folder. Done 2026-12-01 on `u1.lan` through the tunnel. Found: deleting a folder that holds a file removes both (by design, now in `docs/features.md`)
- [x] 4.13 Firmware restart. Done 2026-12-01 on `u1.lan` through PCL (paired via konnect): back in 12 s, stayed connected. Found and fixed in v0.1.2: every reading froze afterwards (Moonraker drops the subscription), while commands still worked. The session now ends on Klipper's ready notice and reconnects. Retested on v0.1.2: offline for about 10 s, then readings and the light followed again

## 5. Things going wrong

- [ ] 5.1 Filament runout or tangle pause shows as Paused (reason not shown: known gap)
- [ ] 5.2 Printer power-cycled: reconnects, same device
- [x] 5.3 Server restarted during a print. Done 2026-12-01 on `u1.lan` with `swatch_PLA_23m29s.gcode` (head 3, black PLA, 23 min): restarted at 30 %; reconnected within seconds as the same job with the same start time, and finished as one job
- [ ] 5.4 Network to the printer dropped for a minute during a print
- [ ] 5.5 Sending a file larger than the printer's free space is refused cleanly
- [ ] 5.6 A printer error (for example a heater fault) shows as Error

## 6. Automation

- [x] 6.1 A scheduled run of the image workflow finds nothing to do and passes. Seen 2026-12-01 16:17 UTC: scheduled run, success, 17 s
- [ ] 6.2 A new driver tag produces a new image at the next run
- [ ] 6.3 The next Prusa Connect release produces an image (or a clear failed run if the SDK changed)

## 6b. Found while testing, not yet decided

- [x] 6b.1 Busy state. Built in v0.1.3 from Klipper's `idle_timeout`; seen on `u1.lan` during a filament load

## 7. Not built yet (decide whether to build before testing)

- [x] 7.1 Load filament. Built in v0.1.3 and done 2026-12-01 on `u1.lan`: PCL's load command with no head named loaded the one head with filament waiting (head 1, untyped orange) in 2 min, PCL showing Busy then Idle; head 3 (black PLA) was loaded the same way as raw G-code first. Unload done 2026-12-01 on `u1.lan`: PCL's unload command with no head named homed the printer, then unloaded head 1 and head 3 in turn (heat to 250 °C, retract), 3 min 45 s in all, PCL showing Busy throughout and heaters off after. The printer keeps listing each head's filament until it is pulled out of the port, and so does PCL
- [ ] 7.2 Pause reasons and the printer's prompts
- [x] 7.3 Camera: document the U1's snapshot/stream address for the Cameras tab. Done 2026-12-01: `docs/camera.md`. Both U1s added to the live server as generic cameras through the API; a 1920×1080 snapshot and the MJPEG live view came back through the server for each. Not looked at on the Cameras tab in a browser
