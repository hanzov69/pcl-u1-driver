# What works and what does not

Everything here works the same for a printer the server dials and for one that
dials in through konnect, with one exception noted under Files.

## The printer

- Vendor **Snapmaker**, model **U1**, and the factory serial the printer
  reports. The server knows a printer by that serial, so a new address, or a
  switch from one connection way to the other, is still the same printer.
- Firmware version as Klipper reports it.
- Build volume 270 × 270 × 270 mm, Snapmaker's published figure. (The axes
  travel further than that; the driver does not use the travel.)

## State

Idle, Ready, Busy, Printing, Paused, Finished, Stopped and Error, in the words
Prusa Connect's pages and extensions already use. Busy is the printer doing
something that is not a print: homing, calibrating the bed, loading filament. Klipper has no "Ready", so
the driver holds it: **Set ready** marks the bed as clear, and it stays until
you take it back or a print starts.

## The print

File name and path, progress, time printed, time left, filament used, and how
it ended. Time left is the slicer's estimate less the time printed, or worked
out from progress when the file carries no estimate.

The objects on the bed are listed while a print runs, and one object can be
cancelled and restored (Klipper's `exclude_object`; the file has to be sliced
with object labels).

### Which head prints which filament

A file is sliced for filaments numbered 1, 2, 3 and 4, and that numbering need
not match what is loaded where. As the printer's own screen does, the driver
gives each filament a head before the print starts:

- Each filament the file uses goes to a head that holds that material, the
  nearest in colour, one head per filament. Among equal matches the head the
  file was sliced for is kept.
- A head holding filament of unknown type is used only when no head of the
  right type is free.
- If a filament has no head, the print is refused and the reason says which
  filament. Nothing is started on an empty head.
- Through the API, `tool_mapping` on `core.command.start_print` names the heads
  yourself, as a JSON object from the file's filament number to the head, both
  counted from 0: `{"0": 2, "1": 0}` prints the file's first filament with
  head 3 and its second with head 1. Named heads are taken as given.

The heads in use are also what the printer preheats and primes at the start.
A file with no slicer account of its filaments is started as it is.

## Heads

All four heads, with:

- which one is printing now
- nozzle temperature and target, settable per head
- the nozzle size the printer detected, and whether it is a high-flow nozzle
- whether the nozzle is hardened. The printer does not say, so this is read
  off the size: Snapmaker sells the 0.2, 0.6 and 0.8 mm nozzles in hardened
  steel only, and a 0.4 mm nozzle shows as not hardened
- part fan and heat-break fan speed
- filament type and colour, as the printer's screen shows them, whether they
  came from an RFID spool or were entered by hand. An empty head shows none.
- how much filament the head has fed while printing (see below)

### Filament fed per head

Each head has an odometer in the printer's state, for extensions that account
for filament per spool: `/tools/<head>/odometer_e` is the millimetres the head
has fed, and `/tools/<head>/odometer_id` is a number that changes whenever the
odometers start again. A reader takes the difference between two readings
under the same id, and starts again when the id changes. All four heads have a
reading from the moment the printer connects, a head that has fed nothing
reads 0, and a reading only ever goes up.

Klipper keeps no such count. It has one figure for the whole print and says
which head is active, so the driver adds each increase of that figure to the
head that is active at the time. That has limits:

- **A tool change can put a little on the wrong head.** The increase between
  two readings goes wholly to the head active at the later one. The printer
  reports about four times a second, so this is at most what is extruded in
  one such interval per tool change, a fraction of a millimetre. The total
  over all heads is not affected.
- **Only printing counts.** Filament fed by Load, by the Extrude command or at
  the printer's screen is not in Klipper's figure, and so not on any odometer.
- **The odometers start again with the connection.** After a server restart,
  a dropped connection, a firmware restart or the top cover being plugged in
  or out, every head reads 0 under a new id. What was fed while the printer
  was not connected is not counted for any head. The per-print total
  (`/job/filament_used_mm`) is Klipper's own and is not affected.
- If the printer names no active head, the filament fed meanwhile is held
  and goes to the next head it names.

## Loading and unloading filament

Filament pushed into a head's port is held there until it is loaded. **Load**
runs the printer's own loading sequence: it homes if it has to, heats the
nozzle to the temperature the printer picks for that spool, feeds, flushes,
and switches the heater off again. It takes about two minutes a head.

Prusa Connect's Load and Unload buttons name no head, so:

- **Load** loads every head that has filament waiting at its port.
- **Unload** unloads every head that is loaded.

Through the API, both commands take `tool` (0 to 3) to act on one head.

After an unload the filament is back at the port, not out of it. The printer
keeps showing that head's filament until you pull it out, and so does the
server.

### Spools with no tag

The printer reads the material and colour off a tagged spool. Filament with no
tag is reported as "some filament, type unknown", and the head shows as empty
on the server until the printer is told what it is.

Load can tell it. Choosing a material on Prusa Connect's Load button sends the
type, and the driver writes it to the printer's own record for the head before
loading, so the printer heats for that material and every page shows it:

- With no head named, the type goes to every head being loaded and to every
  head already holding filament of unknown type.
- Through the API, `color` sets the colour too, as six or eight hex digits
  (`FF7A00`), and `tool` names one head. Naming a head that is already loaded
  only updates its record; nothing is fed again.
- A spool the printer read a tag from is never overwritten.

```bash
curl -X POST http://<server>:8080/api/v1/devices/<device id>/commands \
  -H "Authorization: Bearer <token>" -H "Content-Type: application/json" \
  -d '{"verb": "core.command.load_filament",
       "args": {"tool": "0", "filament": "PLA", "color": "FF7A00"}}'
```

A load with nothing waiting, or an unload with nothing loaded, is refused with
that reason. The printer shows as Busy while it works.

## Chamber

Chamber temperature, the chamber fan (speed and control), and the light
(brightness and control).

### Top cover

The U1's top cover is an accessory with an air purifier, plugged into the
printer by one cable. The driver reads whether that cable is connected:

- With a cover, the printer is the model **U1 Top Cover** and gets the picture
  with the hood. Without, it is **U1** with the open-top picture.
- The cover's recirculation fan speed is shown as the second chamber fan.
- `/chamber/top_cover` in the printer's state is `true` or `false`, for
  anything reading the API.

Things to know:

- It is "connected", not "fitted". A cover lifted off with its cable still in
  reads as present, and one sitting in place unplugged reads as absent.
- A printer's model is fixed while it is connected, so **plugging the cover in
  or out reconnects the printer**: it is offline for a few seconds, then back
  with the other name and picture.
- During a print the reconnect waits until the print has ended.
- Prusa Connect has one chamber fan control. It drives the printer's own
  chamber fan. The cover's exhaust and recirculation fans are not controllable
  from the server.

## Files

The printer's `gcodes` folder is one storage, with its free space. Folders and
printable files are listed; each file has the slicer's print time, layer
height, materials and thumbnail. A change made on the printer's screen or by a
slicer shows on the server without a refresh.

From the server you can create a folder, delete a file or folder, start a file
that is on the printer, or send a file from the server's storage and start it.
A file that was sent is checked by size on the printer before it is started.
A file of a name the printer already has is refused, not overwritten.

**Deleting a folder deletes everything in it**, as it does on the printer's
own screen.

For a printer that dials in, sending a file needs konnect 0.4.0 or newer.

Klipper's own folders (`calibration_data`, `shaper_calibrate`) and hidden
files are left out of the listing.

## Controls

Start, pause, resume and stop. Set ready, cancel ready, set idle. Bed and
nozzle temperatures. Home, jog X, Y and Z, extrude, disable the motors. Print
speed and flow. Bed mesh calibration. Chamber fan and light. Raw G-code.
Firmware restart.

A command the printer has no means for is not offered. The driver asks the
printer what it has when it connects.

## What it does not do

- **Say why it paused.** A U1 that stops for a filament runout or a tangled
  spool shows as Paused, without the reason and without the buttons the
  printer's screen offers.
- **Cameras.** A driver cannot offer one. The U1's own camera is added on
  the server, once per printer: see [The U1's camera](camera.md).
- **Tell a hardened 0.4 mm nozzle from a stainless one.** The printer reports
  no nozzle material, so a 0.4 mm nozzle always shows as not hardened.
- **Moonraker API keys.** None is sent, so a printer the server dials has to
  trust the server's address.
- **Capability profiles.** Prusa Connect shows the notice "No capability
  profile covered this model and firmware" on every printer of a community
  driver. It is harmless: all of the driver's features are in force. Only
  Prusa's own drivers can supply the table that would silence it.
