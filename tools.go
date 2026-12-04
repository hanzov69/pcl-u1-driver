package u1

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// Klipper names its extruders `extruder`, `extruder1`, `extruder2` and on
// (klippy/kinematics/extruder.py). Each one is a head of the tool tree:
// `extruder` is head "0", `extruder1` is head "1".
//
// The U1 has four of them and no multi-material unit. The filament in each
// head is in material.go. Klipper reports no nozzle type. Snapmaker's firmware
// reports two things about a nozzle, and appendNozzleKind reads them.

// extruderPrefix is the name every extruder object starts with.
const extruderPrefix = "extruder"

// toolOf is the tool index an object name is, counted from 0, and false for
// an object that is not an extruder.
func toolOf(object string) (int, bool) {
	rest, found := strings.CutPrefix(object, extruderPrefix)
	if !found {
		return 0, false
	}

	if rest == "" {
		return 0, true
	}

	n, err := strconv.Atoi(rest)
	if err != nil || n < 1 || strconv.Itoa(n) != rest {
		return 0, false
	}

	return n, true
}

// extruderName is the extruder object a head is, the reverse of toolOf.
func extruderName(tool int) string {
	if tool == 0 {
		return extruderPrefix
	}

	return extruderPrefix + strconv.Itoa(tool)
}

// extrudersOf is the extruder objects a machine lists, in tool order.
func extrudersOf(objects []string) []string {
	var out []string

	for _, object := range objects {
		if _, ok := toolOf(object); ok {
			out = append(out, object)
		}
	}

	slices.SortFunc(out, func(a, b string) int {
		ta, _ := toolOf(a)
		tb, _ := toolOf(b)

		return ta - tb
	})

	return out
}

// extruderConfig is the part of an extruder section this driver reads.
type extruderConfig struct {
	NozzleDiameter json.RawMessage `json:"nozzle_diameter"`
}

// toolPatches reports the tools of the configuration: the head count, each
// head enabled, each nozzle diameter. A single head is always active.
//
// nozzles is what the machine itself says is fitted to each head, indexed by
// head. It wins over the configuration, which carries what the firmware
// shipped with and not what a person screwed in.
func toolPatches(dumped configDump, extruders []string, nozzles []float64) []connectorapi.StatePatch {
	if len(extruders) == 0 {
		return nil
	}

	out := []connectorapi.StatePatch{{
		Path:  connectorapi.ToolCountPath,
		Value: json.RawMessage(strconv.Itoa(len(extruders))),
	}}

	if len(extruders) == 1 {
		out = append(out, connectorapi.StatePatch{
			Path: connectorapi.ToolPath("0", connectorapi.ToolActive), Value: json.RawMessage(`true`),
		})
	}

	for _, object := range extruders {
		tool, _ := toolOf(object)
		head := connectorapi.HeadID(tool)

		out = append(
			out,
			connectorapi.StatePatch{
				Path:  connectorapi.ToolPath(head, connectorapi.ToolEnabled),
				Value: json.RawMessage(`true`),
			},
			connectorapi.StatePatch{
				Path:  connectorapi.ToolPath(head, connectorapi.ToolType),
				Value: json.RawMessage(strconv.Quote(connectorapi.ToolTypeHead)),
			},
		)

		if tool < len(nozzles) && nozzles[tool] > 0 {
			out = append(out, connectorapi.StatePatch{
				Path:  connectorapi.ToolPath(head, connectorapi.FeatureNozzleDiameter),
				Value: json.RawMessage(strconv.FormatFloat(nozzles[tool], 'f', -1, 64)),
			})

			continue
		}

		var configured extruderConfig
		if json.Unmarshal(dumped.Settings[object], &configured) != nil || len(configured.NozzleDiameter) == 0 {
			continue
		}

		out = append(out, connectorapi.StatePatch{
			Path:  connectorapi.ToolPath(head, connectorapi.FeatureNozzleDiameter),
			Value: configured.NozzleDiameter,
		})
	}

	return out
}

// heads is what this driver knows about the heads between two readings. The
// readings of every extruder go under its head, also with one extruder.
type heads struct {
	// count is how many extruders the machine lists.
	count int
}

// appendReadings writes each extruder's nozzle readings under its head. With
// several heads, toolhead.extruder says which one is active.
func (h *heads) appendReadings(
	out []connectorapi.StatePatch, objects map[string]map[string]json.RawMessage,
) []connectorapi.StatePatch {
	if active, named := toolOf(klipperText(objects[objectToolhead]["extruder"])); named {
		for tool := 0; h.count > 1 && tool < h.count; tool++ {
			out = append(out, connectorapi.StatePatch{
				Path:  connectorapi.ToolPath(connectorapi.HeadID(tool), connectorapi.ToolActive),
				Value: json.RawMessage(strconv.FormatBool(tool == active)),
			})
		}
	}

	names := make([]string, 0, len(objects))
	for object := range objects {
		names = append(names, object)
	}

	for _, object := range extrudersOf(names) {
		tool, _ := toolOf(object)
		head := connectorapi.HeadID(tool)

		// nozzle_diameter is Snapmaker's addition to the extruder object: the
		// nozzle the machine detected on that head, which follows a swap.
		for field, member := range map[string]string{
			"temperature": connectorapi.NozzleTemp, "target": connectorapi.NozzleTargetTemp,
			"nozzle_diameter": connectorapi.FeatureNozzleDiameter,
		} {
			if reading := objects[object][field]; len(reading) > 0 {
				out = append(out, connectorapi.StatePatch{Path: connectorapi.ToolPath(head, member), Value: reading})
			}
		}

		out = appendNozzleKind(out, head, objects[object])
	}

	return out
}

// What Snapmaker's firmware says about the nozzle on a head, beside its
// diameter, and what Snapmaker sells.
const (
	// fieldNozzleFlow is standard or high_flow.
	fieldNozzleFlow = "nozzle_volume_type"
	// flowStandard is the nozzle that is not a high-flow one.
	flowStandard = "standard"
	// stainlessNozzle is the one diameter Snapmaker sells in stainless steel,
	// in millimetres. Every other diameter it sells is hardened steel.
	stainlessNozzle = 0.4
	// nozzleTolerance is how far a reading may be from a nominal diameter.
	nozzleTolerance = 0.01
)

// appendNozzleKind writes whether the nozzle on a head is a high-flow one and
// whether it is hardened.
//
// The firmware reports the first. It reports nothing about the material, so
// the second is read off the diameter: Snapmaker sells the 0.2, 0.6 and 0.8
// nozzles in hardened steel only. A 0.4 is reported as not hardened, which is
// what the printer ships with. A hardened 0.4 is sold too, and nothing tells
// the two apart, so a person who fitted one reads the cautious answer.
func appendNozzleKind(
	out []connectorapi.StatePatch, head connectorapi.ToolID, readings map[string]json.RawMessage,
) []connectorapi.StatePatch {
	if flow := klipperText(readings[fieldNozzleFlow]); flow != "" {
		out = append(out, connectorapi.StatePatch{
			Path:  connectorapi.ToolPath(head, connectorapi.FeatureNozzleHighFlow),
			Value: json.RawMessage(strconv.FormatBool(flow != flowStandard)),
		})
	}

	if diameter, ok := nozzleReading(readings["nozzle_diameter"]); ok {
		hardened := math.Abs(diameter-stainlessNozzle) > nozzleTolerance

		out = append(out, connectorapi.StatePatch{
			Path:  connectorapi.ToolPath(head, connectorapi.FeatureNozzleHardened),
			Value: json.RawMessage(strconv.FormatBool(hardened)),
		})
	}

	return out
}

// nozzleReading is a nozzle diameter in millimetres, which a firmware has
// spelled as a number and as text.
func nozzleReading(raw json.RawMessage) (float64, bool) {
	if text := klipperText(raw); text != "" {
		raw = json.RawMessage(strings.TrimSpace(text))
	}

	var number json.Number
	if len(raw) == 0 || json.Unmarshal(raw, &number) != nil {
		return 0, false
	}

	value, err := number.Float64()

	return value, err == nil && value > 0 && !math.IsInf(value, 0)
}
