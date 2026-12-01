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
// A spool with no tag is filament the machine knows nothing about: it reports
// the head as holding some, of no type. A load that names a type, and
// optionally a colour, writes them to the machine's own record for the head
// first (SET_PRINT_FILAMENT_CONFIG, the command its screen uses), so the
// machine heats for that material and every page shows it. A spool the
// machine read a tag from is left as the tag says.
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

	// What an untagged spool is recorded as, beside the type a caller names.
	untaggedVendor  = "Generic"
	untaggedSubType = "Basic"
	// typeUnknown is the type of a head the machine has no record for.
	typeUnknown = "NONE"
)

// spools is what the machine has on record for each head's filament.
type spools struct {
	Types    []string `json:"filament_type"`
	Official []bool   `json:"filament_official"`
}

func (r spools) untyped(head int) bool {
	return head >= len(r.Types) || r.Types[head] == "" || r.Types[head] == typeUnknown
}

func (r spools) tagged(head int) bool { return head < len(r.Official) && r.Official[head] }

// naming is the type and colour a caller gave for a load.
type naming struct {
	material string
	rgba     string
}

func (n naming) given() bool { return n.material != "" || n.rgba != "" }

// namingOf reads and checks the two. They are written into gcode, so they are
// held to what a filament type and a colour can be.
func namingOf(cmd connectorapi.Command) (naming, string) {
	var named naming

	if material := strings.TrimSpace(cmd.Args["filament"]); material != "" {
		for _, char := range material {
			plain := char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z' || char >= '0' && char <= '9'
			if !plain && char != '-' && char != '+' {
				return naming{}, "a filament type is letters, digits, + and -, and " + strconv.Quote(material) + " is not"
			}
		}

		named.material = material
	}

	if colour := strings.TrimPrefix(strings.TrimSpace(cmd.Args["color"]), "#"); colour != "" {
		if len(colour) == rgbDigits {
			colour += "FF"
		}

		if _, err := strconv.ParseUint(colour, 16, 32); err != nil || len(colour) != rgbaDigits {
			return naming{}, "a colour is six or eight hex digits, such as FF7A00"
		}

		named.rgba = strings.ToUpper(colour)
	}

	return named, ""
}

const (
	rgbDigits  = 6
	rgbaDigits = 8
)

// line is the gcode that records the naming for one head.
func (n naming) line(head int) string {
	line := "SET_PRINT_FILAMENT_CONFIG CONFIG_EXTRUDER=" + strconv.Itoa(head)

	if n.material != "" {
		line += " VENDOR=" + untaggedVendor + " FILAMENT_TYPE=" + n.material + " FILAMENT_SUBTYPE=" + untaggedSubType
	}

	if n.rgba != "" {
		line += " FILAMENT_COLOR_RGBA=" + n.rgba
	}

	return line
}

// feedChannel is one head's port, as filament_feed reports it.
type feedChannel struct {
	Detected bool   `json:"filament_detected"`
	State    string `json:"channel_state"`
}

// feeds reads every head's port and whether the machine is homed. The two
// feeder modules each carry two heads, keyed extruder0 to extruder3.
func (s *Session) feeds(ctx context.Context) (heads map[int]feedChannel, record spools, homed bool, err error) {
	var reply statusReply

	asked := map[string]any{"objects": map[string]any{
		objectFeedLeft: nil, objectFeedRight: nil, objectToolhead: []string{"homed_axes"},
		objectPrintTaskConfig: []string{"filament_type", "filament_official"},
	}}
	if err = s.rpc(ctx, methodObjectsQuery, asked, &reply); err != nil {
		return nil, spools{}, false, err
	}

	_ = json.Unmarshal(reply.Status[objectPrintTaskConfig], &record)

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

	return heads, record, toolhead.Homed == homedAll, nil
}

// feed loads or unloads. It answers once the firmware has taken the command,
// like every script that outlasts this session's timeout: a load is minutes.
func (s *Session) feed(ctx context.Context, cmd connectorapi.Command) (connectorapi.Result, error) {
	loading := cmd.Verb == VerbLoadFilament

	var named naming

	if loading {
		var refusal string
		if named, refusal = namingOf(cmd); refusal != "" {
			return connectorapi.Result{OK: false, MachineReason: refusal}, nil
		}
	}

	heads, record, homed, err := s.feeds(ctx)
	if err != nil {
		return s.answer1(nil, err)
	}

	var (
		// moved is the heads the feeder is run for, and recorded is the
		// heads whose filament is named, which is those and, with no head
		// asked for, every head holding filament of no type.
		moved, recorded []int
	)

	if asked, given := cmd.Args["tool"]; given {
		head, convErr := strconv.Atoi(asked)
		if _, known := heads[head]; convErr != nil || !known {
			return connectorapi.Result{OK: false, MachineReason: "this machine has no head " + asked}, nil
		}

		moved, recorded = []int{head}, []int{head}
	} else {
		for head := range max(s.reader.heads.count, 1) {
			channel, known := heads[head]
			if !known {
				continue
			}

			waiting := channel.Detected && channel.State != feedLoaded

			switch {
			case loading && waiting:
				moved, recorded = append(moved, head), append(recorded, head)
			case loading && channel.Detected && record.untyped(head):
				recorded = append(recorded, head)
			case !loading && channel.State == feedLoaded:
				moved = append(moved, head)
			}
		}
	}

	var (
		lines  []string
		tagged bool
	)

	if named.given() {
		for _, head := range recorded {
			// A tag is the spool saying what it is.
			if record.tagged(head) {
				tagged = true

				continue
			}

			lines = append(lines, named.line(head))
		}
	}

	// A head that is loaded already is not fed again, by the firmware's own
	// rule, so naming one is how its filament alone is recorded.
	feeding := moved[:0:0]

	for _, head := range moved {
		if !loading || heads[head].State != feedLoaded {
			feeding = append(feeding, head)
		}
	}

	if len(feeding) > 0 {
		lines = append(lines, feedScript(loading, homed, feeding))
	}

	if len(lines) == 0 {
		if tagged {
			return connectorapi.Result{
				OK:            false,
				MachineReason: "that head is loaded from a tagged spool, and its filament is what the tag says",
			}, nil
		}

		if loading {
			return connectorapi.Result{OK: false, MachineReason: "no head has filament waiting at its port"}, nil
		}

		return connectorapi.Result{OK: false, MachineReason: "no head is loaded"}, nil
	}

	return s.script(ctx, strings.Join(lines, "\n"))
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
