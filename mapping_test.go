package u1_test

import (
	"testing"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/stretchr/testify/require"

	u1 "github.com/hanzov69/pcl-u1-driver"
	"github.com/hanzov69/pcl-u1-driver/u1sim"
)

// The simulated U1 holds red-orange PLA in head 0, nothing in head 1, red PLA
// in head 2 and brown PETG in head 3.

// TestAPrintIsGivenTheHeadsThatHoldItsFilaments: a file sliced for its first
// two filaments is not printed with heads 0 and 1 because of their numbers.
// Each filament goes to a loaded head of its type, nearest in colour, and the
// machine is told so the way its own screen tells it, before the print starts.
func TestAPrintIsGivenTheHeadsThatHoldItsFilaments(t *testing.T) {
	t.Parallel()

	bothWays(t, func(t *testing.T, session connectorapi.Session, machine *u1sim.Host) {
		// Brown PETG and red PLA: head 3 and head 2.
		machine.Slice("two.gcode", []float64{897.58, 952.71}, "PETG;PLA", []string{"#704A30", "#F52020"})
		require.True(t, do(t, session, u1.VerbStartPrint, map[string]string{"path": "local/two.gcode"}).OK)
		require.Contains(t, machine.Scripts(),
			"SET_PRINT_EXTRUDER_MAP CONFIG_EXTRUDER=0 MAP_EXTRUDER=3\n"+
				"SET_PRINT_EXTRUDER_MAP CONFIG_EXTRUDER=1 MAP_EXTRUDER=2\n"+
				"SET_PRINT_USED_EXTRUDERS EXTRUDERS=2,3")
		require.True(t, machine.Called("printer.print.start"))

		// Only the filaments a file uses are placed, and among equal matches
		// the head the file was sliced for is kept: its third, PLA of no
		// colour, stays on head 2.
		machine.Slice("third.gcode", []float64{0, 0, 120}, "PLA;PLA;PLA", nil)
		require.True(t, do(t, session, u1.VerbStartPrint, map[string]string{"path": "local/third.gcode"}).OK)
		require.Contains(t, machine.Scripts(),
			"SET_PRINT_EXTRUDER_MAP CONFIG_EXTRUDER=2 MAP_EXTRUDER=2\nSET_PRINT_USED_EXTRUDERS EXTRUDERS=2")

		// The heads a caller names are taken as named.
		require.True(t, do(t, session, u1.VerbStartPrint,
			map[string]string{"path": "local/two.gcode", "tool_mapping": `{"0":[0],"1":3}`}).OK)
		require.Contains(t, machine.Scripts(),
			"SET_PRINT_EXTRUDER_MAP CONFIG_EXTRUDER=0 MAP_EXTRUDER=0\n"+
				"SET_PRINT_EXTRUDER_MAP CONFIG_EXTRUDER=1 MAP_EXTRUDER=3\n"+
				"SET_PRINT_USED_EXTRUDERS EXTRUDERS=0,3")
	})
}

// TestAPrintWithNoHeadForAFilamentIsRefused: three PLA filaments and two heads
// holding PLA. The print is refused with the reason, and is not started on an
// empty head.
func TestAPrintWithNoHeadForAFilamentIsRefused(t *testing.T) {
	t.Parallel()

	bothWays(t, func(t *testing.T, session connectorapi.Session, machine *u1sim.Host) {
		machine.Slice("three.gcode", []float64{10, 10, 10}, "PLA;PLA;PLA", nil)

		result := do(t, session, u1.VerbStartPrint, map[string]string{"path": "local/three.gcode"})
		require.False(t, result.OK)
		require.Contains(t, result.MachineReason, "no free head has it loaded")
		require.False(t, machine.Called("printer.print.start"))

		for _, bad := range []string{`{"0":7}`, `[2,0]`, `{"x":1}`, `{}`} {
			result = do(t, session, u1.VerbStartPrint,
				map[string]string{"path": "local/three.gcode", "tool_mapping": bad})
			require.False(t, result.OK, bad)
		}

		require.False(t, machine.Called("printer.print.start"))
	})
}

// TestTheHeadOfEachToolNumberIsReported: the machine's table, as the tool
// tree's G-code tool map.
func TestTheHeadOfEachToolNumberIsReported(t *testing.T) {
	t.Parallel()

	bothWays(t, func(t *testing.T, session connectorapi.Session, machine *u1sim.Host) {
		collect(t, session, map[string]string{"/gcode_tool_map/0": `"0"`, "/gcode_tool_map/3": `"3"`})

		machine.Push(map[string]map[string]any{
			"print_task_config": {"extruder_map_table": []any{2, 0, 2, 3, 0, 0, 0, 0}},
		})
		collect(t, session, map[string]string{"/gcode_tool_map/0": `"2"`, "/gcode_tool_map/1": `"0"`})
	})
}

// TestTheHeadsArgumentIsDeclared: the host refuses an argument a driver did
// not declare.
func TestTheHeadsArgumentIsDeclared(t *testing.T) {
	t.Parallel()

	bothWays(t, func(t *testing.T, session connectorapi.Session, _ *u1sim.Host) {
		caps, _ := session.Capabilities()
		require.True(t, caps.Has(connectorapi.ArgumentKey(u1.VerbStartPrint, "tool_mapping")))
	})
}
