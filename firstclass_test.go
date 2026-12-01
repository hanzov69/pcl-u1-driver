package u1_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	u1 "github.com/hanzov69/pcl-u1-driver"
	"github.com/hanzov69/pcl-u1-driver/u1sim"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// content is a file the host offers, held in memory.
type content []byte

func (c content) Size() int64 { return int64(len(c)) }

func (c content) Open(_ context.Context, offset int64) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(c[min(offset, int64(len(c))):])), nil
}

// bothWays runs one case against a machine the driver dialled and against the
// same machine dialling in, because every feature has to hold either way.
func bothWays(t *testing.T, run func(t *testing.T, session connectorapi.Session, machine *u1sim.Host)) {
	t.Helper()

	t.Run("dialled", func(t *testing.T) {
		t.Parallel()

		machine := startMachine(t, u1sim.U1())
		run(t, connect(t, machine), machine)
	})

	t.Run("dialling in", func(t *testing.T) {
		t.Parallel()

		machine := startMachine(t, u1sim.U1())
		driver := u1.NewDriver(0)
		taking, baseURL := mount(t, driver)

		require.NoError(t, dialIn(t, driver, baseURL, machine, u1sim.U1Serial))
		run(t, await(t, taking), machine)
	})
}

func do(t *testing.T, session connectorapi.Session, verb connectorapi.Capability, args map[string]string) connectorapi.Result {
	t.Helper()

	caps, _ := session.Capabilities()
	require.True(t, caps.Has(verb), "%s is not offered", verb)

	result, err := session.Do(t.Context(), connectorapi.Command{Verb: verb, Args: args})
	require.NoError(t, err)

	return result
}

// TestTheStorageIsListedAndChanged walks the files a page shows: the one
// storage, a folder, one file with what its slicer wrote and its picture,
// and the folder and file changes a page makes through commands.
func TestTheStorageIsListedAndChanged(t *testing.T) {
	t.Parallel()

	bothWays(t, func(t *testing.T, session connectorapi.Session, machine *u1sim.Host) {
		machine.PutFile("bracket.gcode", []byte("G28\n"))
		machine.PutFile("notes.txt", []byte("not a print"))
		machine.PutFile(".hidden.gcode", []byte("G28\n"))

		files, ok := connectorapi.Files(session)
		require.True(t, ok)

		storages, err := files.Storages(t.Context())
		require.NoError(t, err)
		require.Len(t, storages, 1)
		require.Equal(t, "local", storages[0].Name)
		require.True(t, storages[0].FreeSpaceKnown)
		require.Positive(t, storages[0].FreeSpace)

		top, err := files.List(t.Context(), "")
		require.NoError(t, err)
		require.Equal(t, "local", top.Entries[0].Path)

		require.True(t, do(t, session, connectorapi.VerbCreateFolder, map[string]string{"path": "local/parts"}).OK)
		require.False(t, do(t, session, connectorapi.VerbCreateFolder, map[string]string{"path": "local/parts"}).OK,
			"a folder that is already there was made again")

		listing, err := files.List(t.Context(), "local")
		require.NoError(t, err)

		names := map[string]bool{}
		for _, entry := range listing.Entries {
			names[entry.Path] = entry.Folder
		}

		require.Equal(t, map[string]bool{"local/bracket.gcode": false, "local/parts": true}, names,
			"only printable files and folders are listed")

		one, err := files.List(t.Context(), "local/bracket.gcode")
		require.NoError(t, err)
		require.Empty(t, one.Entries)
		require.Equal(t, "bracket.gcode", one.Directory.Name)
		require.EqualValues(t, 4, one.Directory.Size)
		require.EqualValues(t, 4478, one.Directory.EstimatedSeconds)
		require.Equal(t, "PLA;PETG", one.Directory.Material)
		require.Equal(t, u1sim.Thumbnail, one.Directory.Preview, "the slicer's picture did not arrive")

		_, err = files.List(t.Context(), "local/absent.gcode")
		require.ErrorIs(t, err, connectorapi.ErrListingRefused)

		_, err = files.List(t.Context(), "local/../etc")
		require.Error(t, err, "a path that leaves the storage reached the machine")

		require.True(t, do(t, session, connectorapi.VerbDeleteFile, map[string]string{"path": "local/bracket.gcode"}).OK)

		_, held := machine.File("bracket.gcode")
		require.False(t, held)

		require.True(t, do(t, session, connectorapi.VerbDeleteFolder, map[string]string{"path": "local/parts"}).OK)
	})
}

// TestAFileIsSentAndPrinted is the whole of printing from the server: the
// file lands, its size is confirmed, and the print starts from it.
func TestAFileIsSentAndPrinted(t *testing.T) {
	t.Parallel()

	bothWays(t, func(t *testing.T, session connectorapi.Session, machine *u1sim.Host) {
		uploads, ok := connectorapi.Uploads(session)
		require.True(t, ok)

		// Larger than one frame, so the tunnel carries it in parts.
		sent := content(bytes.Repeat([]byte("G1 X10 Y10 E1\n"), 40000))

		var reports []connectorapi.Progress

		err := uploads.Send(t.Context(), connectorapi.Upload{
			Path: "local/jobs/cube.gcode", Content: sent,
			Progress: func(p connectorapi.Progress) { reports = append(reports, p) },
		})
		require.NoError(t, err)

		landed, held := machine.File("jobs/cube.gcode")
		require.True(t, held)
		require.Equal(t, []byte(sent), landed)

		require.GreaterOrEqual(t, len(reports), 3)
		require.Zero(t, reports[0].Sent)
		require.Equal(t, sent.Size(), reports[len(reports)-1].Sent)
		require.True(t, reports[len(reports)-1].Known)

		err = uploads.Send(t.Context(), connectorapi.Upload{Path: "elsewhere/cube.gcode", Content: sent})
		require.ErrorIs(t, err, connectorapi.ErrTransferRefused)

		require.True(t, do(t, session, connectorapi.VerbSetPrinterReady, nil).OK)
		collect(t, session, map[string]string{"/state": `"READY"`})

		require.False(t, do(t, session, u1.VerbStartPrint, map[string]string{"path": "local/absent.gcode"}).OK)
		require.True(t, do(t, session, u1.VerbStartPrint, map[string]string{"path": "local/jobs/cube.gcode"}).OK)

		tree := collect(t, session, map[string]string{
			"/state":       `"PRINTING"`,
			"/job/path":    `"local/jobs/cube.gcode"`,
			"/job/display": `"cube.gcode"`,
		})
		require.NotEmpty(t, tree["/job/id"])

		// The slicer's time for the file, less the time printed.
		require.Eventually(t, func() bool {
			machine.Push(map[string]map[string]any{"print_stats": {"print_duration": 478.0}})

			return collectWithin(session, "/job/time_remaining", `4000`, 200*time.Millisecond)
		}, settle, 50*time.Millisecond)

		machine.Push(map[string]map[string]any{"exclude_object": {
			"objects": []any{map[string]any{"name": "cube_1"}, map[string]any{"name": "cube_2"}},
		}})
		collect(t, session, map[string]string{
			"/job/objects": `[{"id":0,"name":"cube_1","cancelled":false},{"id":1,"name":"cube_2","cancelled":false}]`,
		})

		require.True(t, do(t, session, u1.VerbCancelObject, map[string]string{"id": "1"}).OK)
		require.Contains(t, machine.Scripts(), "EXCLUDE_OBJECT NAME=cube_2")

		machine.Push(map[string]map[string]any{
			"print_stats": {"state": "complete"}, "display_status": {"progress": 0.97},
		})
		collect(t, session, map[string]string{
			"/state": `"FINISHED"`, "/job/outcome": `"finished"`, "/job/progress": `100`, "/job/time_remaining": `0`,
		})

		require.True(t, do(t, session, u1.VerbSetIdle, nil).OK)
		require.Contains(t, machine.Scripts(), "SDCARD_RESET_FILE")
	})
}

// collectWithin drains patches for a while and says whether one path took
// one value.
func collectWithin(session connectorapi.Session, path, value string, within time.Duration) bool {
	deadline := time.After(within)

	for {
		select {
		case patch, open := <-session.State():
			if !open {
				return false
			}

			if patch.Path == path && string(patch.Value) == value {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

// TestTheControlsBecomeTheMachinesOwnCommands pins the gcode each control
// sends, which is the only part of a control a fake can prove.
func TestTheControlsBecomeTheMachinesOwnCommands(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	session := connect(t, machine)

	for _, c := range []struct {
		verb connectorapi.Capability
		args map[string]string
		line string
	}{
		{u1.VerbHome, nil, "G28"},
		{u1.VerbHome, map[string]string{"axis": "xy"}, "G28 X Y"},
		{u1.VerbMove, map[string]string{"x": "-10", "feedrate": "3000"}, "G91\nG1 X-10 F3000"},
		{u1.VerbMoveZ, map[string]string{"distance": "0.1", "feedrate": "600"}, "G91\nG1 Z0.1 F600"},
		{u1.VerbMoveE, map[string]string{"length": "5", "feedrate": "300"}, "M83\nG1 E5 F300"},
		{u1.VerbDisableSteppers, nil, "M84"},
		{u1.VerbSetSpeed, map[string]string{"speed": "120"}, "M220 S120"},
		{u1.VerbSetFlow, map[string]string{"flow": "95"}, "M221 S95"},
		{u1.VerbSendGcode, map[string]string{"gcode": "M117 hello"}, "M117 hello"},
		{u1.VerbMeshBedLeveling, nil, "G28\nAUTO_BED_MESH_CALIBRATE\nM140 S0"},
		{u1.VerbChamberFan, map[string]string{"chamber.fan_pwm_target": "40"}, "SET_FAN_SPEED FAN=cavity_fan SPEED=0.40"},
		{u1.VerbChamberLED, map[string]string{"chamber.led_intensity": "100"}, "SET_LED LED=cavity_led WHITE=1.00"},
	} {
		require.True(t, do(t, session, c.verb, c.args).OK, "%s", c.verb)

		last := machine.Scripts()[len(machine.Scripts())-1]
		require.Contains(t, last, c.line, "%s", c.verb)
	}

	jog := machine.Scripts()[2]
	require.True(t, strings.HasPrefix(jog, "SAVE_GCODE_STATE") && strings.Contains(jog, "RESTORE_GCODE_STATE"),
		"a jog left the machine in relative positioning: %q", jog)

	_, err := session.Do(t.Context(), connectorapi.Command{Verb: u1.VerbHome, Args: map[string]string{"axis": "Q"}})
	require.Error(t, err)

	require.True(t, do(t, session, u1.VerbResetPrinter, nil).OK)
	require.True(t, machine.Called("printer.firmware_restart"))
}

// TestTheChamberAndTheFansAreReported reads what a U1 has that a plain
// Klipper machine does not.
func TestTheChamberAndTheFansAreReported(t *testing.T) {
	t.Parallel()

	session := connect(t, startMachine(t, u1sim.U1()))

	collect(t, session, map[string]string{
		"/temperature/chamber":       `23`,
		"/chamber/fan_pwm_target":    `50`,
		"/chamber/fan_1_rpm":         `2400`,
		"/chamber/led_intensity":     `80`,
		"/tools/0/print_fan_rpm":     `1200`,
		"/tools/0/heatbreak_fan_rpm": `5100`,
	})
}

// TestReadyIsHeldUntilItIsTakenBackOrAPrintStarts is the one state Klipper
// has no word for.
func TestReadyIsHeldUntilItIsTakenBackOrAPrintStarts(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	session := connect(t, machine)

	collect(t, session, map[string]string{"/state": `"IDLE"`})
	require.True(t, do(t, session, connectorapi.VerbSetPrinterReady, nil).OK)
	collect(t, session, map[string]string{"/state": `"READY"`})
	require.True(t, do(t, session, u1.VerbCancelReady, nil).OK)
	collect(t, session, map[string]string{"/state": `"IDLE"`})

	require.True(t, do(t, session, connectorapi.VerbSetPrinterReady, nil).OK)
	machine.Push(map[string]map[string]any{"print_stats": {"state": "printing", "filename": "a.gcode"}})
	collect(t, session, map[string]string{"/state": `"PRINTING"`})
	machine.Push(map[string]map[string]any{"print_stats": {"state": "complete"}})
	collect(t, session, map[string]string{"/state": `"FINISHED"`})
}

// TestAFileSomebodyElsePutThereIsTold reads the change a slicer or the
// machine's own screen makes.
func TestAFileSomebodyElsePutThereIsTold(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	session := connect(t, machine)

	watching, ok := session.(interface {
		FilesChanged() <-chan connectorapi.FileChange
	})
	require.True(t, ok)

	machine.PutFile("from-the-slicer.gcode", []byte("G28\n"))

	select {
	case change := <-watching.FilesChanged():
		require.Equal(t, "local/from-the-slicer.gcode", change.File.Path)
		require.False(t, change.Removed)
	case <-time.After(settle):
		t.Fatal("the host was not told of a file somebody else put there")
	}
}

// TestAnOlderRelayIsOfferedNoUpload keeps a machine whose konnect is from
// before the relay's own calls working: everything but sending it a file.
func TestAnOlderRelayIsOfferedNoUpload(t *testing.T) {
	t.Parallel()

	plainRelays.Store(t.Name(), true)

	machine := startMachine(t, u1sim.U1())
	driver := u1.NewDriver(0)
	taking, baseURL := mount(t, driver)

	require.NoError(t, dialIn(t, driver, baseURL, machine, u1sim.U1Serial))

	session := await(t, taking)
	caps, _ := session.Capabilities()

	require.False(t, caps.Has(connectorapi.VerbFileUpload), "a relay that cannot take a file was offered one")
	require.True(t, caps.Has(u1.VerbStartPrint))
	require.True(t, caps.Has(connectorapi.VerbSendFileInfo))
}
