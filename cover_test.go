package u1_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"

	u1 "github.com/hanzov69/pcl-u1-driver"
	"github.com/hanzov69/pcl-u1-driver/u1sim"
)

// TestAU1IsToldFromOneUnderItsTopCover: the cover is in the model, which is
// the word a page chooses a picture by, and in the tree.
func TestAU1IsToldFromOneUnderItsTopCover(t *testing.T) {
	t.Parallel()

	open := connect(t, startMachine(t, u1sim.U1()))
	require.Equal(t, "U1", open.Identity().Model)
	collect(t, open, map[string]string{"/chamber/top_cover": `false`})

	covered := connect(t, startMachine(t, u1sim.U1WithTopCover()))
	require.Equal(t, "U1 Top Cover", covered.Identity().Model)
	collect(t, covered, map[string]string{
		"/chamber/top_cover": `true`,
		"/chamber/fan_2_rpm": `1800`,
		// The chamber fan is the machine's own and not the cover's.
		"/chamber/fan_1_rpm": `2400`,
	})
}

// TestBothModelsAreDeclaredWithAPicture: a model the dialect does not declare
// has no row and no picture on a page.
func TestBothModelsAreDeclaredWithAPicture(t *testing.T) {
	t.Parallel()

	types, err := connectorapi.NewRegistry()
	require.NoError(t, err)

	registration, err := types.Lookup(u1.Type)
	require.NoError(t, err)

	dialect := registration.Dialect()
	require.NoError(t, connectorapi.ValidateDialect(dialect))

	pictures := map[string][]byte{}
	for _, model := range dialect.Models {
		require.Equal(t, connectorapi.ArtworkWebP, model.Artwork.MediaType, model.Model)
		pictures[model.Model] = model.Artwork.Bytes
	}

	require.NotEmpty(t, pictures["U1"])
	require.NotEmpty(t, pictures["U1 Top Cover"])
	require.NotEqual(t, pictures["U1"], pictures["U1 Top Cover"])
}

// ended waits for the session to end, which is its patch channel closing.
func ended(session connectorapi.Session, within time.Duration) bool {
	deadline := time.After(within)

	for {
		select {
		case _, open := <-session.State():
			if !open {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

// TestACoverPluggedInEndsTheSession: a session's model is fixed, so the one
// that follows has to be a new one. It holds for a machine that was dialled
// and for one that dialled in.
func TestACoverPluggedInEndsTheSession(t *testing.T) {
	t.Parallel()

	bothWays(t, func(t *testing.T, session connectorapi.Session, machine *u1sim.Host) {
		require.Equal(t, "U1", session.Identity().Model)

		machine.Push(map[string]map[string]any{"purifier": {"power_detected": true}})
		require.True(t, ended(session, settle), "the session outlived the cover it did not name")
	})
}

// TestACoverIsWaitedOutByAPrint: the print's row is named by this session.
func TestACoverIsWaitedOutByAPrint(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	session := connect(t, machine)

	machine.Push(map[string]map[string]any{"print_stats": {"state": "printing", "filename": "a.gcode"}})
	collect(t, session, map[string]string{"/state": `"PRINTING"`})

	machine.Push(map[string]map[string]any{"purifier": {"power_detected": true}})
	collect(t, session, map[string]string{"/chamber/top_cover": `true`})
	require.False(t, ended(session, 300*time.Millisecond), "the session ended under a print")

	machine.Push(map[string]map[string]any{"print_stats": {"state": "complete"}})
	require.True(t, ended(session, settle), "the session outlived the print")
}

// TestACoverThatDidNotMoveEndsNothing: the reading repeats, and only a change
// is worth a new session.
func TestACoverThatDidNotMoveEndsNothing(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1WithTopCover())
	session := connect(t, machine)

	machine.Push(map[string]map[string]any{"purifier": {"power_detected": true}})
	require.False(t, ended(session, 300*time.Millisecond))
}

// TestAKlipperRestartEndsTheSession: Moonraker drops the subscription when
// Klipper restarts, so a session that stayed would show its last reading for
// good. Found on a real U1, where the bed read 55 °C after it had cooled.
func TestAKlipperRestartEndsTheSession(t *testing.T) {
	t.Parallel()

	bothWays(t, func(t *testing.T, session connectorapi.Session, machine *u1sim.Host) {
		machine.Notify("notify_klippy_ready", []any{})
		require.True(t, ended(session, settle), "the session outlived the subscription it read")
	})
}

// TestAKlipperShutdownIsAnError: Klipper stopping itself over a fault is told
// by Moonraker and by nothing in print_stats.
func TestAKlipperShutdownIsAnError(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	session := connect(t, machine)

	collect(t, session, map[string]string{"/state": `"IDLE"`})
	machine.Notify("notify_klippy_shutdown", []any{})
	collect(t, session, map[string]string{"/state": `"ERROR"`})
}
