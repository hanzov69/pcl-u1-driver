package u1_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	u1 "github.com/hanzov69/pcl-u1-driver"
	"github.com/hanzov69/pcl-u1-driver/u1sim"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// TestAU1NamesItself is the identity half of what a U1 says that a plain
// Klipper machine does not. The serial is the factory one, and the unit is
// derived from it and not from the address, because a U1 takes its address
// from DHCP.
func TestAU1NamesItself(t *testing.T) {
	t.Parallel()

	session := connect(t, startMachine(t, u1sim.U1()))
	identity := session.Identity()

	require.Equal(t, "Snapmaker", identity.Vendor)
	require.Equal(t, "U1", identity.Model)
	require.Equal(t, u1sim.U1Serial, identity.Serial)
	require.Equal(t, "snapmaker-u1:"+u1sim.U1Serial, identity.UnitUID)
	require.Equal(t, "2.0.0-paxx12-24", identity.Firmware.String())
}

// TestAnOperatorsUnitOutlivesTheSerial keeps a unit an operator wrote. It is
// what lets a machine that was added before it reported a serial stay the
// device it was.
func TestAnOperatorsUnitOutlivesTheSerial(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	driver := u1.NewDriver(0)

	session, err := driver.Connect(t.Context(), connectorapi.Endpoint{
		Address: machine.Address(),
		Options: map[string]string{"unit_uid": "u1-two"},
	}, driver.Baseline())
	require.NoError(t, err)

	t.Cleanup(func() { require.NoError(t, session.Close()) })

	require.Equal(t, "u1-two", session.Identity().UnitUID)
	require.Equal(t, u1sim.U1Serial, session.Identity().Serial)
}

// TestAU1ReportsFourHeadsAndWhatIsInThem reads the tool tree of the opening
// reading: the head count, the nozzle the machine says is fitted and not the
// one its configuration shipped with, and the filament of each head with its
// colour.
func TestAU1ReportsFourHeadsAndWhatIsInThem(t *testing.T) {
	t.Parallel()

	session := connect(t, startMachine(t, u1sim.U1()))

	const material = "/material_package_instance/package/material/"

	collect(t, session, map[string]string{
		"/tool_count":                                      `4`,
		"/tools/0/type":                                    `"FFF_PRINT_HEAD"`,
		"/tools/3/active":                                  `true`,
		"/tools/0/active":                                  `false`,
		"/tools/0/features/nozzle_diameter":                `0.4`,
		"/tools/3/features/nozzle_diameter":                `0.6`,
		"/tools/0/features/nozzle_high_flow":               `false`,
		"/tools/1/features/nozzle_high_flow":               `true`,
		"/tools/0/features/nozzle_hardened":                `false`,
		"/tools/3/features/nozzle_hardened":                `true`,
		"/tools/2/nozzle_temp":                             `215.43`,
		"/tools/0" + material + "abbreviation":             `"PLA"`,
		"/tools/0" + material + "type":                     `"PLA"`,
		"/tools/0" + material + "primary_color/color_rgba": `"#e72f1dff"`,
		"/tools/1" + material + "abbreviation":             `""`,
		"/tools/1" + material + "primary_color/color_rgba": `null`,
		"/tools/3" + material + "abbreviation":             `"PETG"`,
		"/tools/3" + material + "primary_color/color_rgba": `"#6f4c2fff"`,
		"/build_volume/x":                                  `270`,
		"/build_volume/z":                                  `270`,
	})
}

// TestAFilamentChangeArrivesInTwoFrames pins the reading Moonraker really
// sends. It carries only the array that changed, and filament_exist follows
// filament_type, so a head that has a type and no filament yet stays empty.
func TestAFilamentChangeArrivesInTwoFrames(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	session := connect(t, machine)

	const abbreviation = "/tools/1/material_package_instance/package/material/abbreviation"

	collect(t, session, map[string]string{abbreviation: `""`})

	machine.Push(map[string]map[string]any{
		"print_task_config": {"filament_type": []any{"PLA", "ABS", "PLA", "PETG"}},
	})
	machine.Push(map[string]map[string]any{
		"extruder": {"temperature": 31.5},
	})

	tree := collect(t, session, map[string]string{"/tools/0/nozzle_temp": `31.5`})
	require.Equal(t, `""`, tree[abbreviation], "a head with a type and no filament was reported loaded")

	machine.Push(map[string]map[string]any{
		"print_task_config": {"filament_exist": []any{true, true, true, true}},
	})

	collect(t, session, map[string]string{
		abbreviation: `"ABS"`,
		"/tools/1/material_package_instance/package/material/primary_color/color_rgba": `"#ffffffff"`,
	})
}

// TestEachHeadCountsTheFilamentItFed follows a two-colour print. Klipper has
// one figure for the print and the name of the active extruder, and the
// driver makes an odometer for each head out of the two. What it writes is
// read back the way an extension reads it, through ReadTools.
func TestEachHeadCountsTheFilamentItFed(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	session := connect(t, machine)

	// Every head has a reading before anything is printed. Head 3 is the
	// active one on the simulated machine.
	opening := collect(t, session, map[string]string{
		"/tools/0/odometer_e": `0`, "/tools/1/odometer_e": `0`,
		"/tools/2/odometer_e": `0`, "/tools/3/odometer_e": `0`,
	})

	machine.Push(map[string]map[string]any{
		"print_stats": {"state": "printing", "filename": "two.gcode", "filament_used": 0.0},
	})
	machine.Push(map[string]map[string]any{"print_stats": {"filament_used": 120.5}})
	machine.Push(map[string]map[string]any{
		"toolhead": {"extruder": "extruder"}, "print_stats": {"filament_used": 121.0},
	})
	machine.Push(map[string]map[string]any{"print_stats": {"filament_used": 150.0}})

	tree := collect(t, session, map[string]string{
		"/tools/3/odometer_e": `120.5`, "/tools/0/odometer_e": `29.5`,
	})

	// The ids are written once, with the opening reading.
	state := map[string]json.RawMessage{}

	for _, read := range []map[string]string{opening, tree} {
		for path, value := range read {
			state[path] = json.RawMessage(value)
		}
	}

	tools := connectorapi.ReadTools(state)
	for head, want := range []float64{29.5, 0, 0, 120.5} {
		tool := tools.Tools[connectorapi.HeadID(head)]
		require.NotNil(t, tool.OdometerE, "head %d has no reading", head)
		require.NotNil(t, tool.OdometerID, "head %d has no odometer id", head)
		require.InDelta(t, want, *tool.OdometerE, 0, "head %d", head)
		require.Equal(t, *tools.Tools["0"].OdometerID, *tool.OdometerID)
	}
}

// TestAPlainMoonrakerIsStillAMachine connects to a Moonraker with no
// product_info and no print_task_config. Nothing the U1 adds may be what a
// session depends on.
func TestAPlainMoonrakerIsStillAMachine(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.Options{Refused: map[string]string{
		"machine.system_info": "Method not found",
	}})

	session := connect(t, machine)

	require.Empty(t, session.Identity().Serial)
	collect(t, session, map[string]string{"/tool_count": `1`, "/tools/0/features/nozzle_diameter": `0.4`})
}
