package u1

import (
	"encoding/json"
	"strconv"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// The space a U1 print may fill is 270 x 270 x 270 mm, which is the figure
// Snapmaker publishes for the machine (https://www.snapmaker.com/snapmaker-u1,
// "Build Volume").
//
// It is carried here and not read from the configuration, as the Moonraker
// example reads it, because a U1's axes travel further than a print may go: a
// machine read on 2026-11-28 configures stepper_x 0 to 271, stepper_y 0 to 335
// and stepper_z -6 to 275. The extra travel in Y is where the heads park.
const buildVolumeMM = 270

// buildVolumePatches reports the volume of a U1.
func buildVolumePatches() []connectorapi.StatePatch {
	value := json.RawMessage(strconv.Itoa(buildVolumeMM))

	return []connectorapi.StatePatch{
		{Path: connectorapi.BuildVolumeXPath, Value: value},
		{Path: connectorapi.BuildVolumeYPath, Value: value},
		{Path: connectorapi.BuildVolumeZPath, Value: value},
	}
}
