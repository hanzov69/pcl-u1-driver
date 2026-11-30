package u1

import (
	"encoding/json"
	"strings"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// The filament in each head of a U1 is in the Klipper object
// print_task_config, which is what the touchscreen shows: a spool's RFID tag
// fills it, and so does a person at the screen. It reports one array for each
// attribute, indexed by head:
//
//	filament_type        ["PLA", "NONE", "PLA", "PETG"]
//	filament_exist       [true, false, true, true]
//	filament_color_rgba  ["E72F1DFF", "FFFFFFFF", "F72323FF", "6F4C2FFF"]
//
// Moonraker sends only the arrays that changed, and filament_exist can arrive
// a frame after filament_type, so the last reading of each array is held.

// noFilamentType is how the firmware spells the type of an empty head.
const noFilamentType = "NONE"

// filament is the last reading of each print_task_config array.
type filament struct {
	types  []string
	colors []string
	// exists is nil until the machine has reported it. A head is then taken
	// as loaded when it names a type.
	exists []bool
}

// appendMaterials folds one reading of print_task_config into what is held and
// writes the material of every head. A frame that does not carry the object
// writes nothing.
func (f *filament) appendMaterials(
	out []connectorapi.StatePatch, config map[string]json.RawMessage, heads int,
) []connectorapi.StatePatch {
	if config == nil {
		return out
	}

	changed := readArray(config["filament_type"], &f.types)
	changed = readArray(config["filament_color_rgba"], &f.colors) || changed
	changed = readArray(config["filament_exist"], &f.exists) || changed

	if !changed || f.types == nil {
		return out
	}

	for head := 0; head < len(f.types) && (heads == 0 || head < heads); head++ {
		out = f.appendHead(out, head)
	}

	return out
}

// appendHead writes what one head is loaded with. An empty head is the empty
// abbreviation, which is how the tool tree says nothing is loaded, and its
// type and colour are removed.
func (f *filament) appendHead(out []connectorapi.StatePatch, head int) []connectorapi.StatePatch {
	id := connectorapi.HeadID(head)
	kind := strings.TrimSpace(f.types[head])

	loaded := kind != "" && !strings.EqualFold(kind, noFilamentType)
	if head < len(f.exists) {
		loaded = loaded && f.exists[head]
	}

	if !loaded {
		return append(
			appendText(out, connectorapi.ToolPath(id, connectorapi.MaterialAbbreviation), connectorapi.NoMaterial),
			removal(connectorapi.ToolPath(id, connectorapi.MaterialType)),
			removal(connectorapi.ToolPath(id, connectorapi.MaterialColor)),
		)
	}

	out = appendText(out, connectorapi.ToolPath(id, connectorapi.MaterialAbbreviation), kind)
	out = appendText(out, connectorapi.ToolPath(id, connectorapi.MaterialType), kind)

	color := ""
	if head < len(f.colors) {
		color = colorOf(f.colors[head])
	}

	if color == "" {
		return append(out, removal(connectorapi.ToolPath(id, connectorapi.MaterialColor)))
	}

	return appendText(out, connectorapi.ToolPath(id, connectorapi.MaterialColor), color)
}

// colorOf is a colour as the tool tree spells one, #rrggbbaa, from the
// firmware's RRGGBBAA. Anything else is empty: a page puts the colour into its
// CSS, so no other text is passed on.
func colorOf(reported string) string {
	color := "#" + strings.ToLower(strings.TrimPrefix(strings.TrimSpace(reported), "#"))
	if !connectorapi.ValidColor(color) {
		return ""
	}

	return color
}

// removal takes one path out of the tree.
func removal(path string) connectorapi.StatePatch {
	return connectorapi.StatePatch{Path: path, Value: json.RawMessage(`null`)}
}

// readArray reads one reported array into its place and says whether the
// frame carried one this build can read.
func readArray[T any](raw json.RawMessage, into *[]T) bool {
	if len(raw) == 0 {
		return false
	}

	var read []T
	if json.Unmarshal(raw, &read) != nil || read == nil {
		return false
	}

	*into = read

	return true
}
