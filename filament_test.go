package u1_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"

	u1 "github.com/hanzov69/pcl-u1-driver"
	"github.com/hanzov69/pcl-u1-driver/u1sim"
)

// TestFilamentIsLoadedAndUnloadedByTheFirmwaresOwnCommand: the simulated U1
// has head 0 loaded and head 2 with filament waiting, and is not homed.
func TestFilamentIsLoadedAndUnloadedByTheFirmwaresOwnCommand(t *testing.T) {
	t.Parallel()

	bothWays(t, func(t *testing.T, session connectorapi.Session, machine *u1sim.Host) {
		// No head named: every head with filament waiting, homed first.
		require.True(t, do(t, session, u1.VerbLoadFilament, nil).OK)
		require.Contains(t, machine.Scripts(), "G28\nAUTO_FEEDING EXTRUDER=2 LOAD=1")

		// A type and a colour for a spool with no tag: written to the
		// machine's record for the head, then the head is loaded. Head 2 is
		// the one waiting. Head 0 is loaded and has a type, so it is left.
		require.True(t, do(t, session, u1.VerbLoadFilament,
			map[string]string{"filament": "PETG", "color": "#ff7a00"}).OK)
		require.Contains(t, machine.Scripts(),
			"SET_PRINT_FILAMENT_CONFIG CONFIG_EXTRUDER=2 VENDOR=Generic FILAMENT_TYPE=PETG FILAMENT_SUBTYPE=Basic"+
				" FILAMENT_COLOR_RGBA=FF7A00FF\nG28\nAUTO_FEEDING EXTRUDER=2 LOAD=1")

		// A head that is loaded, named with a type: recorded, and not fed again.
		require.True(t, do(t, session, u1.VerbLoadFilament, map[string]string{"filament": "ASA", "tool": "0"}).OK)
		require.Contains(t, machine.Scripts(),
			"SET_PRINT_FILAMENT_CONFIG CONFIG_EXTRUDER=0 VENDOR=Generic FILAMENT_TYPE=ASA FILAMENT_SUBTYPE=Basic")

		// What is written into gcode is held to what a type and a colour are.
		for _, bad := range []map[string]string{{"filament": "PLA M104 S300"}, {"color": "orange"}} {
			require.False(t, do(t, session, u1.VerbLoadFilament, bad).OK)
		}

		// No head named: every head that is loaded.
		require.True(t, do(t, session, u1.VerbUnloadFilament, nil).OK)
		require.Contains(t, machine.Scripts(),
			"G28\nAUTO_FEEDING EXTRUDER=0 UNLOAD=1 STAGE=prepare\nAUTO_FEEDING EXTRUDER=0 UNLOAD=1 STAGE=doing")
	})
}

// TestTheLoadArgumentsAreDeclared: the host refuses an argument a driver did
// not declare, before the driver sees it. A case that calls the session
// directly does not notice, and v0.1.4 shipped without `color` that way.
func TestTheLoadArgumentsAreDeclared(t *testing.T) {
	t.Parallel()

	declared := u1.NewDriver(0).Baseline()

	for _, key := range []connectorapi.Capability{
		connectorapi.ArgumentKey(u1.VerbLoadFilament, "filament"),
		connectorapi.ArgumentKey(u1.VerbLoadFilament, "color"),
		connectorapi.ArgumentKey(u1.VerbLoadFilament, "tool"),
		connectorapi.ArgumentKey(u1.VerbUnloadFilament, "tool"),
	} {
		require.Contains(t, declared, key)
	}

	require.Empty(t, declared.Problems())

	session := connect(t, startMachine(t, u1sim.U1()))
	resolved, _ := session.Capabilities()
	require.Contains(t, resolved, connectorapi.ArgumentKey(u1.VerbLoadFilament, "color"))
}

// TestALoadWithNothingToLoadIsRefused: the firmware would be asked to feed
// from an empty port.
func TestALoadWithNothingToLoadIsRefused(t *testing.T) {
	t.Parallel()

	opts := u1sim.U1()
	opts.Status["filament_feed right"] = map[string]any{
		"extruder2": map[string]any{"filament_detected": false, "channel_state": "wait_insert"},
		"extruder3": map[string]any{"filament_detected": false, "channel_state": "wait_insert"},
	}

	machine := startMachine(t, opts)
	session := connect(t, machine)

	result := do(t, session, u1.VerbLoadFilament, nil)
	require.False(t, result.OK)
	require.Contains(t, result.MachineReason, "no head has filament waiting")
}

// TestAMachineWorkingThroughCommandsIsBusy: homing, a bed mesh and a filament
// load are minutes in which print_stats says standby.
func TestAMachineWorkingThroughCommandsIsBusy(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	session := connect(t, machine)

	collect(t, session, map[string]string{"/state": `"IDLE"`})
	machine.Push(map[string]map[string]any{"idle_timeout": {"state": "Printing"}})
	collect(t, session, map[string]string{"/state": `"BUSY"`})
	machine.Push(map[string]map[string]any{"idle_timeout": {"state": "Ready"}})
	collect(t, session, map[string]string{"/state": `"IDLE"`})

	// A print is a print, whatever idle_timeout says of it.
	machine.Push(map[string]map[string]any{
		"idle_timeout": {"state": "Printing"},
		"print_stats":  {"state": "printing", "filename": "a.gcode"},
	})
	collect(t, session, map[string]string{"/state": `"PRINTING"`})
}

// TestASessionThatBeginsUnderAPrintReadsItsSlicersTime: after a server
// restart the print is already on the bed when the session starts. Found on a
// real print, where the time left fell back to progress and wandered.
func TestASessionThatBeginsUnderAPrintReadsItsSlicersTime(t *testing.T) {
	t.Parallel()

	opts := u1sim.U1()
	opts.Status["print_stats"] = map[string]any{
		"state": "printing", "filename": "bracket.gcode", "print_duration": 478.0, "filament_used": 10.0,
	}
	opts.Status["display_status"] = map[string]any{"progress": 0.5}

	machine := startMachine(t, opts)
	machine.PutFile("bracket.gcode", []byte("G28\n"))

	session := connect(t, machine)

	require.Eventually(t, func() bool {
		// The slicer said 4478 s and 478 are printed. From progress alone it
		// would be 478.
		machine.Push(map[string]map[string]any{"print_stats": {"print_duration": 478.0}})

		return collectWithin(session, "/job/time_remaining", `4000`, 200*time.Millisecond)
	}, settle, 50*time.Millisecond)
}
