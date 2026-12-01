package u1

import (
	"encoding/json"
	"math"
	"path"
	"slices"
	"strconv"
	"sync/atomic"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// What a U1 reports beyond a plain Klipper machine's print, bed and heads:
// its chamber, its fans, the objects of the print, and how long is left.

const (
	jobPathPath      = connectorapi.JobPathPath
	jobDisplayPath   = connectorapi.JobDisplayPath
	jobRemainingPath = connectorapi.JobTimeRemainingPath
	jobObjectsPath   = connectorapi.JobObjectsPath

	chamberPath       = "/temperature/chamber"
	chamberFanPath    = "/chamber/fan_pwm_target"
	chamberFanRPMPath = "/chamber/fan_1_rpm"
	coverFanRPMPath   = "/chamber/fan_2_rpm"
	chamberLEDPath    = "/chamber/led_intensity"

	jsonNull = "null"
)

// live is what a command needs to know about the last reading, held so that
// the goroutine carrying out a command can read it.
type live struct {
	// ready is the operator having said the bed is clear.
	ready atomic.Bool
	// busy is Klipper working through commands with no print on the bed.
	busy atomic.Bool
	// klipper is the last print_stats.state.
	klipper atomic.Value
	// estimate is the slicer's time for the print on the bed, in seconds.
	estimate atomic.Int64
	// names is the objects of the print, in the order of /job/objects.
	names atomic.Value
}

// statePatch is /state for the last reading, with what the operator said.
func (r *reader) statePatch() (connectorapi.StatePatch, bool) {
	reported, _ := r.live.klipper.Load().(string)
	if reported == "" {
		return connectorapi.StatePatch{}, false
	}

	encoded, err := json.Marshal(r.word(reported))
	if err != nil {
		return connectorapi.StatePatch{}, false
	}

	return connectorapi.StatePatch{Path: statePath, Value: encoded}, true
}

// word is the state a Klipper word is reported as.
func (r *reader) word(reported string) string {
	word, known := stateWords[reported]
	if !known {
		return upper(reported)
	}

	free := word == string(stateIdle) || word == string(stateFinished) || word == string(stateStopped)
	if free && r.live.busy.Load() {
		return string(stateBusy)
	}

	if free && r.live.ready.Load() {
		return string(stateReady)
	}

	return word
}

func (r *reader) objectNames() []string {
	names, _ := r.live.names.Load().([]string)

	return names
}

// present is a reading that is there and is not null.
func present1(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != jsonNull }

func appendPresent(out []connectorapi.StatePatch, raw json.RawMessage, where string) []connectorapi.StatePatch {
	if !present1(raw) {
		return out
	}

	return append(out, connectorapi.StatePatch{Path: where, Value: raw})
}

func appendNumber(out []connectorapi.StatePatch, where string, value float64) []connectorapi.StatePatch {
	return append(out, connectorapi.StatePatch{
		Path: where, Value: json.RawMessage(strconv.FormatFloat(value, 'f', -1, 64)),
	})
}

// appendChamber writes the chamber's temperature, its fans and its light.
func appendChamber(
	out []connectorapi.StatePatch, objects map[string]map[string]json.RawMessage,
) []connectorapi.StatePatch {
	out = appendPresent(out, objects[objectCavity]["temperature"], chamberPath)

	fan := objects[objectCavityFan]
	if present1(fan["speed"]) {
		out = appendScaled(out, fan["speed"], chamberFanPath)
	}

	out = appendPresent(out, fan["rpm"], chamberFanRPMPath)

	// The light is one white channel, the last of the four Klipper reports.
	var colors [][]float64
	if json.Unmarshal(objects[objectCavityLED]["color_data"], &colors) == nil && len(colors) > 0 && len(colors[0]) > 0 {
		out = appendNumber(out, chamberLEDPath, math.Round(slices.Max(colors[0])*percent))
	}

	return out
}

// headFans are the two fans of one head: the part fan and the one on the
// heat break. Head 0's part fan is Klipper's own `fan`.
func headFans(head int) (part, heatbreak string) {
	part = objectPartFan
	if head > 0 {
		part = "fan_generic e" + strconv.Itoa(head) + "_fan"
	}

	return part, "heater_fan e" + strconv.Itoa(head) + "_nozzle_fan"
}

func (h *heads) appendFans(
	out []connectorapi.StatePatch, objects map[string]map[string]json.RawMessage,
) []connectorapi.StatePatch {
	for head := range max(h.count, 1) {
		part, heatbreak := headFans(head)
		id := connectorapi.HeadID(head)

		out = appendPresent(out, objects[part]["rpm"], connectorapi.ToolPath(id, connectorapi.PrintFanRPM))
		out = appendPresent(out, objects[heatbreak]["rpm"], connectorapi.ToolPath(id, connectorapi.HeatbreakFanRPM))
	}

	return out
}

// fanObjects is every fan object the heads of a machine may have.
func fanObjects(count int) []string {
	out := []string{}

	for head := range max(count, 1) {
		part, heatbreak := headFans(head)
		out = append(out, part, heatbreak)
	}

	return out
}

// printObjects is the last reading of exclude_object. Moonraker sends the two
// lists apart, so both are held.
type printObjects struct {
	names    []string
	excluded []string
}

// appendObjects writes the objects of the print, whole, on every change.
//
// printing is whether a print is on the bed. An idle machine lists no objects,
// and a path under /job is a print to the host, so nothing is written then.
func (r *reader) appendObjects(
	out []connectorapi.StatePatch, exclude map[string]json.RawMessage, printing bool,
) []connectorapi.StatePatch {
	if exclude == nil {
		return out
	}

	changed := false

	if raw := exclude["objects"]; len(raw) > 0 {
		var listed []struct {
			Name string `json:"name"`
		}

		if json.Unmarshal(raw, &listed) == nil {
			r.objects.names = r.objects.names[:0]
			for _, object := range listed {
				r.objects.names = append(r.objects.names, object.Name)
			}

			changed = true
		}
	}

	if readArray(exclude["excluded_objects"], &r.objects.excluded) {
		changed = true
	}

	if !changed {
		return out
	}

	r.live.names.Store(slices.Clone(r.objects.names))

	if !printing {
		return out
	}

	if len(r.objects.names) == 0 {
		return append(out, removal(jobObjectsPath))
	}

	list := make([]connectorapi.JobObject, 0, len(r.objects.names))
	for id, name := range r.objects.names {
		list = append(list, connectorapi.JobObject{
			ID: id, Name: name, Cancelled: slices.Contains(r.objects.excluded, name),
		})
	}

	encoded, err := json.Marshal(list)
	if err != nil {
		return out
	}

	return append(out, connectorapi.StatePatch{Path: jobObjectsPath, Value: encoded})
}

// timing is what the time left is worked out from.
type timing struct {
	printed  float64
	progress float64
}

// appendRemaining writes how long is left: the slicer's time less the time
// printed, and where the file names no time, the time printed scaled by how
// far the print has got.
func (r *reader) appendRemaining(
	out []connectorapi.StatePatch, stats, display map[string]json.RawMessage,
) []connectorapi.StatePatch {
	moved := false

	for raw, into := range map[*json.RawMessage]*float64{
		ptr(stats["print_duration"]): &r.timing.printed, ptr(display["progress"]): &r.timing.progress,
	} {
		if present1(*raw) && json.Unmarshal(*raw, into) == nil {
			moved = true
		}
	}

	if !moved {
		return out
	}

	var left float64

	switch estimate := float64(r.live.estimate.Load()); {
	case estimate > 0:
		left = estimate - r.timing.printed
	case r.timing.progress > 0 && r.timing.printed > 0:
		left = r.timing.printed * (1 - r.timing.progress) / r.timing.progress
	default:
		return out
	}

	return appendNumber(out, jobRemainingPath, math.Max(0, math.Round(left)))
}

func ptr(raw json.RawMessage) *json.RawMessage { return &raw }

// appendFile writes where the print's file is and what to call it.
func appendFile(out []connectorapi.StatePatch, raw json.RawMessage) []connectorapi.StatePatch {
	file := klipperText(raw)
	if file == "" {
		return out
	}

	out = appendText(out, jobPathPath, storageName+"/"+file)

	return appendText(out, jobDisplayPath, path.Base(file))
}
