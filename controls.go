package u1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// Everything a U1 can be asked to do beyond pausing a print and setting a
// heater. Every key is one the published vocabulary names, so the pages and
// extensions that drive a Prusa drive a U1 with the same words.
const (
	VerbStartPrint       = connectorapi.Capability("core.command.start_print")
	VerbCancelReady      = connectorapi.Capability("core.command.cancel_printer_ready")
	VerbSetIdle          = connectorapi.Capability("core.command.set_idle")
	VerbHome             = connectorapi.Capability("core.command.home")
	VerbMove             = connectorapi.Capability("core.command.move")
	VerbMoveZ            = connectorapi.Capability("core.command.move_z")
	VerbMoveE            = connectorapi.Capability("core.command.move_e")
	VerbDisableSteppers  = connectorapi.Capability("core.command.disable_steppers")
	VerbSetSpeed         = connectorapi.Capability("core.command.set_speed")
	VerbSetFlow          = connectorapi.Capability("core.command.set_flow")
	VerbSendGcode        = connectorapi.Capability("core.command.send_gcode")
	VerbForceGcode       = connectorapi.Capability("core.command.force_gcode")
	VerbMeshBedLeveling  = connectorapi.Capability("core.command.mesh_bed_leveling")
	VerbResetPrinter     = connectorapi.Capability("core.command.reset_printer")
	VerbCancelObject     = connectorapi.Capability("core.command.cancel_object")
	VerbUncancelObject   = connectorapi.Capability("core.command.uncancel_object")
	VerbChamberFan       = connectorapi.Capability("core.command.set_chamber_fan_target")
	VerbChamberLED       = connectorapi.Capability("core.command.set_chamber_led_intensity")
	methodFirmwareReboot = "printer.firmware_restart"
)

// The Klipper objects and macros the verbs above need.
const (
	objectVirtualSD     = "virtual_sdcard"
	objectExcludeObject = "exclude_object"
	objectBedMesh       = "bed_mesh"
	objectCavity        = "temperature_sensor cavity"
	objectCavityFan     = "fan_generic cavity_fan"
	objectCavityLED     = "led cavity_led"
	objectPartFan       = "fan"
	macroBedMesh        = "gcode_macro AUTO_BED_MESH_CALIBRATE"
)

// The bounds of the arguments, as the vocabulary declares them for a Prusa.
const (
	pathLimit     = 1024
	gcodeLimit    = 4096
	feedrateLimit = 65535
	factorMin     = 20
	factorMax     = 999
	objectLimit   = 65535
	wholePercent  = 100
)

func arg(verb connectorapi.Capability, name string) connectorapi.Capability {
	return connectorapi.ArgumentKey(verb, name)
}

func flag() connectorapi.Value { return connectorapi.Value{Flag: true} }

func text(limit float64, required bool) connectorapi.Value {
	return connectorapi.Value{
		Flag: true, Kind: connectorapi.KindString, Required: required, Limit: limit, HasLimit: true,
	}
}

func whole(low, high float64, unit connectorapi.Unit) connectorapi.Value {
	return connectorapi.Value{
		Flag: true, Kind: connectorapi.KindInteger, Required: true,
		Min: low, HasMin: true, Limit: high, HasLimit: true, Unit: unit,
	}
}

// optionalWhole is a whole number a caller may leave out.
func optionalWhole(low, high float64) connectorapi.Value {
	value := whole(low, high, "")
	value.Required = false

	return value
}

const (
	// filamentNameLimit is the longest filament name a page sends.
	filamentNameLimit = 32
	// colourLimit is "#rrggbbaa".
	colourLimit = 9
	// toolLimit is the highest head number a U1 has.
	toolLimit = 3
)

func distance(required bool) connectorapi.Value {
	return connectorapi.Value{
		Flag: true, Kind: connectorapi.KindNumber, Required: required, Unit: connectorapi.UnitMillimeter,
	}
}

// baseline is everything this driver's code can do for a U1.
func baseline() connectorapi.Set {
	set := connectorapi.Set{
		VerbSendStateInfo: flag(),
		VerbPausePrint:    flag(),
		VerbResumePrint:   flag(),
		VerbStopPrint:     flag(),
		VerbNozzleTarget:  flag(),
		ArgNozzleTarget:   temperatureArgument(nozzleCeiling),
		ArgNozzleTool:     toolArgumentValue(),
		VerbBedTarget:     flag(),
		ArgBedTarget:      temperatureArgument(bedCeiling),

		connectorapi.VerbSendInfo:     flag(),
		connectorapi.VerbSendFileInfo: flag(),
		connectorapi.VerbCreateFolder: flag(),
		connectorapi.VerbDeleteFile:   flag(),
		connectorapi.VerbDeleteFolder: flag(),
		connectorapi.VerbFileUpload:   flag(),
		VerbStartPrint:                flag(),

		connectorapi.VerbSetPrinterReady: flag(),
		VerbCancelReady:                  flag(),
		VerbSetIdle:                      flag(),

		VerbHome:                     flag(),
		arg(VerbHome, "axis"):        text(3, false),
		VerbMove:                     flag(),
		arg(VerbMove, "feedrate"):    whole(1, feedrateLimit, connectorapi.UnitMillimeterPerMinute),
		arg(VerbMove, "x"):           distance(false),
		arg(VerbMove, "y"):           distance(false),
		VerbMoveZ:                    flag(),
		arg(VerbMoveZ, "distance"):   distance(true),
		arg(VerbMoveZ, "feedrate"):   whole(1, feedrateLimit, connectorapi.UnitMillimeterPerMinute),
		VerbMoveE:                    flag(),
		arg(VerbMoveE, "length"):     distance(true),
		arg(VerbMoveE, "feedrate"):   whole(1, feedrateLimit, connectorapi.UnitMillimeterPerMinute),
		VerbDisableSteppers:          flag(),
		VerbSetSpeed:                 flag(),
		arg(VerbSetSpeed, "speed"):   whole(factorMin, factorMax, connectorapi.UnitPercent),
		VerbSetFlow:                  flag(),
		arg(VerbSetFlow, "flow"):     whole(factorMin, factorMax, connectorapi.UnitPercent),
		VerbSendGcode:                flag(),
		arg(VerbSendGcode, "gcode"):  text(gcodeLimit, true),
		VerbForceGcode:               flag(),
		arg(VerbForceGcode, "gcode"): text(gcodeLimit, true),
		VerbMeshBedLeveling:          flag(),
		VerbResetPrinter:             flag(),

		VerbLoadFilament: flag(),
		// The type, and the colour, of a spool with no tag. See filament.go.
		arg(VerbLoadFilament, "filament"):             text(filamentNameLimit, false),
		arg(VerbLoadFilament, "color"):                text(colourLimit, false),
		arg(VerbLoadFilament, "tool"):                 optionalWhole(0, toolLimit),
		VerbUnloadFilament:                            flag(),
		arg(VerbUnloadFilament, "tool"):               optionalWhole(0, toolLimit),
		VerbCancelObject:                              flag(),
		arg(VerbCancelObject, "id"):                   whole(0, objectLimit, ""),
		VerbUncancelObject:                            flag(),
		arg(VerbUncancelObject, "id"):                 whole(0, objectLimit, ""),
		VerbChamberFan:                                flag(),
		arg(VerbChamberFan, "chamber.fan_pwm_target"): whole(0, wholePercent, connectorapi.UnitPercent),
		VerbChamberLED:                                flag(),
		arg(VerbChamberLED, "chamber.led_intensity"):  whole(0, wholePercent, connectorapi.UnitPercent),
	}

	for _, verb := range []connectorapi.Capability{
		connectorapi.VerbSendFileInfo, connectorapi.VerbCreateFolder,
		connectorapi.VerbDeleteFile, connectorapi.VerbDeleteFolder, VerbStartPrint,
	} {
		set[arg(verb, "path")] = text(pathLimit, true)
	}

	// Which head prints which filament of the file. See mapping.go.
	set[arg(VerbStartPrint, argToolMapping)] = connectorapi.Value{Flag: true, Kind: connectorapi.KindOpaque}

	return set
}

// withArguments copies a verb and every argument key of it.
func withArguments(into, from connectorapi.Set, verbs ...connectorapi.Capability) {
	for _, verb := range verbs {
		for key, value := range from {
			if key == verb || strings.HasPrefix(string(key), string(verb)+"#") {
				into[key] = value
			}
		}
	}
}

// machine is what one U1 said it has, beyond its heaters.
type machine struct {
	objects []string
	// files is whether the storage answered a listing.
	files bool
	// uploads is whether a file can reach it: always over HTTP, and through
	// a relay only when the relay says it takes one.
	uploads bool
}

func (m machine) has(object string) bool { return slices.Contains(m.objects, object) }

// probeAll is the whole third tier: the verbs of the Moonraker example, and
// the rest of what this machine reports the means to do.
func probeAll(m machine, heaters map[string]heaterConfig, extruders int, resolved connectorapi.Set) connectorapi.Set {
	claimed := probe(m.objects, heaters, extruders, resolved)

	withArguments(claimed, resolved, connectorapi.VerbSetPrinterReady, VerbCancelReady, VerbResetPrinter)

	if m.files {
		withArguments(claimed, resolved, connectorapi.VerbSendInfo, connectorapi.VerbSendFileInfo,
			connectorapi.VerbCreateFolder, connectorapi.VerbDeleteFile, connectorapi.VerbDeleteFolder)

		if m.uploads {
			withArguments(claimed, resolved, connectorapi.VerbFileUpload)
		}
	}

	if m.has(objectVirtualSD) {
		withArguments(claimed, resolved, VerbSetIdle)

		if m.files {
			withArguments(claimed, resolved, VerbStartPrint)

			if !m.has(objectPrintTaskConfig) {
				delete(claimed, arg(VerbStartPrint, argToolMapping))
			}
		}
	}

	if m.has(objectToolhead) {
		withArguments(claimed, resolved, VerbHome, VerbMove, VerbMoveZ, VerbDisableSteppers,
			VerbSendGcode, VerbForceGcode)

		if m.has(objectExtruder) {
			withArguments(claimed, resolved, VerbMoveE)
		}
	}

	if m.has(objectGcodeMove) {
		withArguments(claimed, resolved, VerbSetSpeed, VerbSetFlow)
	}

	if m.has(macroBedMesh) || m.has(objectBedMesh) {
		withArguments(claimed, resolved, VerbMeshBedLeveling)
	}

	if m.has(objectExcludeObject) {
		withArguments(claimed, resolved, VerbCancelObject, VerbUncancelObject)
	}

	if m.has(macroAutoFeeding) && m.has(objectFeedLeft) {
		withArguments(claimed, resolved, VerbLoadFilament, VerbUnloadFilament)
	}

	if m.has(objectCavityFan) {
		withArguments(claimed, resolved, VerbChamberFan)
	}

	if m.has(objectCavityLED) {
		withArguments(claimed, resolved, VerbChamberLED)
	}

	return claimed
}

// perform carries out one command the host already checked against the
// resolved set and its argument descriptors.
func (s *Session) perform(ctx context.Context, cmd connectorapi.Command) (connectorapi.Result, error) {
	switch cmd.Verb {
	case VerbSendStateInfo:
		return s.answer1(s.rpcRaw(ctx, methodObjectsQuery, objectsParam(s.asked)))
	case connectorapi.VerbSendInfo:
		_, err := s.List(ctx, storageName)

		return outcome(err)
	case connectorapi.VerbSendFileInfo:
		listing, err := s.List(ctx, cmd.Args["path"])
		if err != nil {
			return outcome(err)
		}

		raw, _ := json.Marshal(listing)

		return connectorapi.Result{OK: true, Raw: raw}, nil
	case connectorapi.VerbCreateFolder:
		return outcome(s.CreateFolder(ctx, cmd.Args["path"]))
	case connectorapi.VerbDeleteFile:
		return outcome(s.DeleteFile(ctx, cmd.Args["path"]))
	case connectorapi.VerbDeleteFolder:
		return outcome(s.DeleteFolder(ctx, cmd.Args["path"]))
	case VerbLoadFilament, VerbUnloadFilament:
		return s.feed(ctx, cmd)
	case VerbStartPrint:
		return s.startPrint(ctx, cmd.Args["path"], cmd.Args[argToolMapping])
	case connectorapi.VerbSetPrinterReady:
		s.setReady(true)

		return connectorapi.Result{OK: true}, nil
	case VerbCancelReady:
		s.setReady(false)

		return connectorapi.Result{OK: true}, nil
	case VerbSetIdle:
		s.setReady(false)

		return s.script(ctx, "SDCARD_RESET_FILE")
	case VerbResetPrinter:
		return s.answer1(s.rpcRaw(ctx, methodFirmwareReboot, nil))
	case VerbPausePrint, VerbResumePrint, VerbStopPrint:
		method, _ := methodFor(cmd.Verb)

		// Moonraker answers these when the machine has done them, and a U1
		// heats its nozzle back up before it resumes and parks before it
		// reports a pause. On a real one the resume took 25 s, the host gave
		// up at 30 and reported a failure for a print that had resumed.
		return s.taken(s.rpcRaw(ctx, method, nil))(ctx)
	default:
		line, err := s.scriptFor(cmd)
		if err != nil {
			return connectorapi.Result{}, err
		}

		return s.script(ctx, line)
	}
}

// rpcRaw is rpc that keeps the machine's own answer.
func (s *Session) rpcRaw(ctx context.Context, method string, params any) (json.RawMessage, error) {
	var raw json.RawMessage

	err := s.rpc(ctx, method, params, &raw)

	return raw, err
}

// answer1 turns an answer and its error into a result. A call the machine
// refused is an answer, and anything else is a failure of the connection.
func (s *Session) answer1(raw json.RawMessage, err error) (connectorapi.Result, error) {
	var refused *refusedCall

	switch {
	case err == nil:
		return connectorapi.Result{OK: true, Raw: raw}, nil
	case errors.As(err, &refused):
		return connectorapi.Result{OK: false, MachineReason: refused.message}, nil
	default:
		return connectorapi.Result{}, err
	}
}

// outcome is the result of a file change made through a command. A refusal
// of the machine's is an answer, as it is for any other command.
func outcome(err error) (connectorapi.Result, error) {
	switch {
	case err == nil:
		return connectorapi.Result{OK: true}, nil
	case errors.Is(err, connectorapi.ErrFileChangeRefused), errors.Is(err, connectorapi.ErrListingRefused):
		return connectorapi.Result{OK: false, MachineReason: err.Error()}, nil
	default:
		return connectorapi.Result{}, err
	}
}

// script runs gcode. Klipper answers a script when it has finished, which
// for a homing or a bed mesh is minutes. A script that is still running when
// this session's own timeout passes was taken, so that is what is reported:
// the caller asked for the move to start, not to be held until it ends.
func (s *Session) script(ctx context.Context, line string) (connectorapi.Result, error) {
	return s.taken(s.rpcRaw(ctx, methodGcodeScript, map[string]any{"script": line}))(ctx)
}

// taken reads the answer to a call the machine may take minutes over. One
// that is still running when this session's own timeout passes, with the
// caller still waiting, was taken, and that is what is reported.
func (s *Session) taken(raw json.RawMessage, err error) func(context.Context) (connectorapi.Result, error) {
	return func(ctx context.Context) (connectorapi.Result, error) {
		if err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return connectorapi.Result{OK: true}, nil
		}

		return s.answer1(raw, err)
	}
}

func (s *Session) startPrint(ctx context.Context, hostPath, heads string) (connectorapi.Result, error) {
	if err := connectorapi.RefusePathEscape(hostPath); err != nil {
		return connectorapi.Result{}, err
	}

	relative, ok := underRoot(hostPath)
	if !ok || relative == "" {
		return connectorapi.Result{OK: false, MachineReason: "that file is not on the storage " + storageName}, nil
	}

	if refusal, err := s.assign(ctx, relative, heads); err != nil || refusal != "" {
		if err != nil {
			return s.answer1(nil, err)
		}

		return connectorapi.Result{OK: false, MachineReason: refusal}, nil
	}

	result, err := s.answer1(s.rpcRaw(ctx, methodPrintStart, map[string]any{"filename": relative}))
	if err == nil && result.OK {
		s.setReady(false)
	}

	return result, err
}

// setReady is the operator saying the bed is clear, or taking that back.
// Klipper has no word for it, so it is held here for the life of the
// connection, and it ends when a print starts.
func (s *Session) setReady(ready bool) {
	s.reader.live.ready.Store(ready)

	if patch, known := s.reader.statePatch(); known {
		s.report(patch)
	}
}

const jogState = "_PRUSA_CONNECT_JOG"

// relativeMove is one jog. The gcode state is saved and put back, so a jog
// leaves the machine in the positioning mode it was in.
func relativeMove(mode, words string, feedrate int) string {
	return "SAVE_GCODE_STATE NAME=" + jogState + "\n" + mode + "\nG1 " + words + " F" + strconv.Itoa(feedrate) +
		"\nRESTORE_GCODE_STATE NAME=" + jogState
}

// number reads one argument the host already checked is a number, and writes
// it the way gcode takes one.
func number(cmd connectorapi.Command, name string) (string, error) {
	value, err := strconv.ParseFloat(cmd.Args[name], 64)
	if err != nil {
		return "", fmt.Errorf("snapmaker-u1: %s takes a number for %s and was given %q", cmd.Verb, name, cmd.Args[name])
	}

	return strconv.FormatFloat(value, 'f', -1, 64), nil
}

func integer(cmd connectorapi.Command, name string) (int, error) {
	value, err := strconv.Atoi(cmd.Args[name])
	if err != nil {
		return 0, fmt.Errorf("snapmaker-u1: %s takes a whole number for %s and was given %q",
			cmd.Verb, name, cmd.Args[name])
	}

	return value, nil
}

// scriptFor is the gcode one command becomes.
//
//nolint:cyclop // one case for each verb, and nothing shared between them.
func (s *Session) scriptFor(cmd connectorapi.Command) (string, error) {
	switch cmd.Verb {
	case VerbNozzleTarget, VerbBedTarget:
		return gcodeFor(cmd)
	case VerbHome:
		return homeScript(cmd.Args["axis"])
	case VerbMove:
		return moveScript(cmd)
	case VerbMoveZ:
		return axisScript(cmd, "G91", "Z", "distance")
	case VerbMoveE:
		return axisScript(cmd, "M83", "E", "length")
	case VerbDisableSteppers:
		return "M84", nil
	case VerbSetSpeed:
		return factorScript(cmd, "M220", "speed")
	case VerbSetFlow:
		return factorScript(cmd, "M221", "flow")
	case VerbSendGcode, VerbForceGcode:
		return cmd.Args["gcode"], nil
	case VerbMeshBedLeveling:
		// Homed first, every time. The U1's macro sets the bed heating and
		// only then moves, so on a machine that is not homed it stopped at
		// "Must home Z axis first" with the bed left on. Homing a machine
		// that is homed costs under a minute of a calibration that takes
		// several.
		//
		// And the bed is switched off after it: the macro heats the bed to
		// probe it warm and leaves it on, which on the machine's own screen
		// is followed by a print and here is followed by nothing.
		if slices.Contains(s.objects, macroBedMesh) {
			return "G28\nAUTO_BED_MESH_CALIBRATE\nM140 S0", nil
		}

		return "G28\nBED_MESH_CALIBRATE", nil
	case VerbCancelObject, VerbUncancelObject:
		return s.objectScript(cmd)
	case VerbChamberFan:
		return fractionScript(cmd, "chamber.fan_pwm_target", "SET_FAN_SPEED FAN=cavity_fan SPEED=")
	case VerbChamberLED:
		return fractionScript(cmd, "chamber.led_intensity", "SET_LED LED=cavity_led WHITE=")
	default:
		return "", fmt.Errorf("snapmaker-u1: %s reaches no call and no gcode line", cmd.Verb)
	}
}

func homeScript(axes string) (string, error) {
	line := "G28"

	for _, axis := range strings.ToUpper(axes) {
		if !strings.ContainsRune("XYZ", axis) {
			return "", fmt.Errorf("snapmaker-u1: home takes the axes X, Y and Z and was given %q", axes)
		}

		line += " " + string(axis)
	}

	return line, nil
}

func moveScript(cmd connectorapi.Command) (string, error) {
	feedrate, err := integer(cmd, "feedrate")
	if err != nil {
		return "", err
	}

	var words []string

	for _, axis := range []string{"x", "y"} {
		if _, given := cmd.Args[axis]; !given {
			continue
		}

		value, numberErr := number(cmd, axis)
		if numberErr != nil {
			return "", numberErr
		}

		words = append(words, strings.ToUpper(axis)+value)
	}

	if len(words) == 0 {
		return "", fmt.Errorf("snapmaker-u1: %s names neither x nor y", cmd.Verb)
	}

	return relativeMove("G91", strings.Join(words, " "), feedrate), nil
}

func axisScript(cmd connectorapi.Command, mode, axis, argument string) (string, error) {
	feedrate, err := integer(cmd, "feedrate")
	if err != nil {
		return "", err
	}

	value, err := number(cmd, argument)
	if err != nil {
		return "", err
	}

	return relativeMove(mode, axis+value, feedrate), nil
}

func factorScript(cmd connectorapi.Command, code, argument string) (string, error) {
	value, err := integer(cmd, argument)
	if err != nil {
		return "", err
	}

	return code + " S" + strconv.Itoa(value), nil
}

// fractionScript is a percentage as Klipper takes one, from zero to one.
func fractionScript(cmd connectorapi.Command, argument, prefix string) (string, error) {
	value, err := integer(cmd, argument)
	if err != nil {
		return "", err
	}

	return prefix + strconv.FormatFloat(float64(value)/wholePercent, 'f', 2, 64), nil
}

// objectScript excludes one object of the print, or takes that back. The id
// is the object's place in the list at /job/objects.
func (s *Session) objectScript(cmd connectorapi.Command) (string, error) {
	id, err := integer(cmd, "id")
	if err != nil {
		return "", err
	}

	names := s.reader.objectNames()
	if id < 0 || id >= len(names) {
		return "", fmt.Errorf("snapmaker-u1: the print has no object %d", id)
	}

	name := names[id]
	if strings.ContainsAny(name, " \t\r\n") {
		return "", fmt.Errorf("snapmaker-u1: the object %q has a name gcode cannot carry", name)
	}

	if cmd.Verb == VerbUncancelObject {
		return "EXCLUDE_OBJECT NAME=" + name + " RESET=1", nil
	}

	return "EXCLUDE_OBJECT NAME=" + name, nil
}
