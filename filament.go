package u1

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// Loading and unloading filament.
//
// A U1 feeds each head from its own port. Filament pushed into a port is
// taken a short way in and held there ("preloaded"); loading is the firmware
// carrying it to the nozzle, heating, and flushing, and it is one command of
// the firmware's own, AUTO_FEEDING, which picks the temperature from what
// the machine knows about the spool. This driver starts that command and
// does none of its steps.
//
// The vocabulary's two verbs name no head, since the printers they were
// written for have one filament path. So here a load with no head named
// loads every head that has filament waiting at its port, and an unload
// with none named unloads every head that is loaded. Both take `tool` for
// one head, as the nozzle temperature does.
const (
	VerbLoadFilament   = connectorapi.Capability("core.command.load_filament")
	VerbUnloadFilament = connectorapi.Capability("core.command.unload_filament")

	macroAutoFeeding = "gcode_macro AUTO_FEEDING"

	objectFeedLeft  = "filament_feed left"
	objectFeedRight = "filament_feed right"

	// feedLoaded is the channel_state of a head whose filament is at the
	// nozzle.
	feedLoaded = "load_finish"

	homedAll = "xyz"
)

// feedChannel is one head's port, as filament_feed reports it.
type feedChannel struct {
	Detected bool   `json:"filament_detected"`
	State    string `json:"channel_state"`
}

// feeds reads every head's port and whether the machine is homed. The two
// feeder modules each carry two heads, keyed extruder0 to extruder3.
func (s *Session) feeds(ctx context.Context) (heads map[int]feedChannel, homed bool, err error) {
	var reply statusReply

	asked := map[string]any{"objects": map[string]any{
		objectFeedLeft: nil, objectFeedRight: nil, objectToolhead: []string{"homed_axes"},
	}}
	if err = s.rpc(ctx, methodObjectsQuery, asked, &reply); err != nil {
		return nil, false, err
	}

	heads = map[int]feedChannel{}

	for _, module := range []string{objectFeedLeft, objectFeedRight} {
		var channels map[string]feedChannel
		if json.Unmarshal(reply.Status[module], &channels) != nil {
			continue
		}

		for name, channel := range channels {
			head, numbered := strings.CutPrefix(name, "extruder")
			if index, convErr := strconv.Atoi(head); numbered && convErr == nil {
				heads[index] = channel
			}
		}
	}

	var toolhead struct {
		Homed string `json:"homed_axes"`
	}

	_ = json.Unmarshal(reply.Status[objectToolhead], &toolhead)

	return heads, toolhead.Homed == homedAll, nil
}

// feed loads or unloads. It answers once the firmware has taken the command,
// like every script that outlasts this session's timeout: a load is minutes.
func (s *Session) feed(ctx context.Context, cmd connectorapi.Command) (connectorapi.Result, error) {
	loading := cmd.Verb == VerbLoadFilament

	heads, homed, err := s.feeds(ctx)
	if err != nil {
		return s.answer1(nil, err)
	}

	var chosen []int

	if named, given := cmd.Args["tool"]; given {
		head, convErr := strconv.Atoi(named)
		if _, known := heads[head]; convErr != nil || !known {
			return connectorapi.Result{OK: false, MachineReason: "this machine has no head " + named}, nil
		}

		chosen = []int{head}
	} else {
		for head := range max(s.reader.heads.count, 1) {
			channel, known := heads[head]
			if !known {
				continue
			}

			waiting := channel.Detected && channel.State != feedLoaded
			if (loading && waiting) || (!loading && channel.State == feedLoaded) {
				chosen = append(chosen, head)
			}
		}
	}

	if len(chosen) == 0 {
		if loading {
			return connectorapi.Result{OK: false, MachineReason: "no head has filament waiting at its port"}, nil
		}

		return connectorapi.Result{OK: false, MachineReason: "no head is loaded"}, nil
	}

	return s.script(ctx, feedScript(loading, homed, chosen))
}

// feedScript is the gcode for the heads chosen. The feeder moves the head to
// where it flushes, so a machine that is not homed is homed first: without
// that the firmware stops with a movement error on its screen.
func feedScript(loading, homed bool, heads []int) string {
	var lines []string

	if !homed {
		lines = append(lines, "G28")
	}

	for _, head := range heads {
		tool := strconv.Itoa(head)

		if loading {
			lines = append(lines, "AUTO_FEEDING EXTRUDER="+tool+" LOAD=1")

			continue
		}

		// The two stages the firmware's own end-of-print unload runs.
		lines = append(lines,
			"AUTO_FEEDING EXTRUDER="+tool+" UNLOAD=1 STAGE=prepare",
			"AUTO_FEEDING EXTRUDER="+tool+" UNLOAD=1 STAGE=doing")
	}

	return strings.Join(lines, "\n")
}
