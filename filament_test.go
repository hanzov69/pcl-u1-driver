package u1_test

import (
	"testing"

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

		// A page that knows the type sends it. It changes nothing.
		require.True(t, do(t, session, u1.VerbLoadFilament, map[string]string{"filament": "PLA"}).OK)

		// One head named.
		require.True(t, do(t, session, u1.VerbLoadFilament, map[string]string{"tool": "0"}).OK)
		require.Contains(t, machine.Scripts(), "G28\nAUTO_FEEDING EXTRUDER=0 LOAD=1")

		// No head named: every head that is loaded.
		require.True(t, do(t, session, u1.VerbUnloadFilament, nil).OK)
		require.Contains(t, machine.Scripts(),
			"G28\nAUTO_FEEDING EXTRUDER=0 UNLOAD=1 STAGE=prepare\nAUTO_FEEDING EXTRUDER=0 UNLOAD=1 STAGE=doing")
	})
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
