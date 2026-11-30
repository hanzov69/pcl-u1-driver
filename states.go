package u1

// The states this dialect reports at /state, the moves between them, and the
// verbs each one accepts. The words are the ones every page and extension of
// the host already knows, so a U1 is offered and refused a print exactly as a
// Prusa is.
//
// READY is the one word Klipper has nothing for. It is an operator saying the
// bed is clear, so it is held by this driver (see setReady) and reported in
// place of IDLE, FINISHED or STOPPED until a print starts or it is taken back.

import (
	"slices"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// The state words, as stateWords writes them.
const (
	stateIdle     connectorapi.StateName = "IDLE"
	stateReady    connectorapi.StateName = "READY"
	statePrinting connectorapi.StateName = "PRINTING"
	statePaused   connectorapi.StateName = "PAUSED"
	stateFinished connectorapi.StateName = "FINISHED"
	stateStopped  connectorapi.StateName = "STOPPED"
	stateError    connectorapi.StateName = "ERROR"
)

// states is this dialect's declared state set.
func states() connectorapi.StateSet {
	// What a U1 takes whatever it is doing.
	always := []connectorapi.Capability{
		VerbSendStateInfo, connectorapi.VerbSendInfo, connectorapi.VerbSendFileInfo,
		connectorapi.VerbCreateFolder, connectorapi.VerbDeleteFile, connectorapi.VerbDeleteFolder,
		connectorapi.VerbFileUpload,
		VerbNozzleTarget, VerbBedTarget, VerbSetSpeed, VerbSetFlow,
		VerbSendGcode, VerbForceGcode, VerbChamberFan, VerbChamberLED,
	}
	// What it takes only with no print on the bed.
	free := append([]connectorapi.Capability{
		VerbStartPrint, VerbHome, VerbMove, VerbMoveZ, VerbMoveE, VerbDisableSteppers,
		VerbMeshBedLeveling, VerbResetPrinter,
	}, always...)
	during := append([]connectorapi.Capability{VerbStopPrint, VerbCancelObject, VerbUncancelObject}, always...)

	with := func(base []connectorapi.Capability, more ...connectorapi.Capability) []connectorapi.Capability {
		return append(slices.Clone(more), base...)
	}

	set := connectorapi.StateSet{
		States: []connectorapi.DeviceState{
			{Name: stateIdle, DisplayName: "Idle", Accepts: with(free, connectorapi.VerbSetPrinterReady)},
			{Name: stateReady, DisplayName: "Ready", Accepts: with(free, VerbCancelReady)},
			{Name: statePrinting, DisplayName: "Printing", Accepts: with(during, VerbPausePrint)},
			{Name: statePaused, DisplayName: "Paused", Accepts: with(during, VerbResumePrint, VerbMoveE)},
			{Name: stateFinished, DisplayName: "Finished", Accepts: with(free, connectorapi.VerbSetPrinterReady, VerbSetIdle)},
			{Name: stateStopped, DisplayName: "Stopped", Accepts: with(free, connectorapi.VerbSetPrinterReady, VerbSetIdle)},
			{Name: stateError, DisplayName: "Error", Accepts: with(free, VerbSetIdle)},
		},
		Transitions: []connectorapi.Transition{
			{From: statePrinting, To: statePaused, Verb: VerbPausePrint},
			{From: statePaused, To: statePrinting, Verb: VerbResumePrint},
			{From: statePrinting, To: stateStopped, Verb: VerbStopPrint},
			{From: statePaused, To: stateStopped, Verb: VerbStopPrint},
			{From: statePrinting, To: stateFinished},
			{From: statePrinting, To: stateError},
			{From: stateReady, To: stateIdle, Verb: VerbCancelReady},
			{From: stateError, To: stateIdle, Verb: VerbSetIdle},
		},
	}

	for _, from := range []connectorapi.StateName{stateIdle, stateReady, stateFinished, stateStopped} {
		set.Transitions = append(set.Transitions,
			// By a command, and from the machine's own screen or its slicer.
			connectorapi.Transition{From: from, To: statePrinting, Verb: VerbStartPrint},
			connectorapi.Transition{From: from, To: statePrinting},
		)
	}

	for _, from := range []connectorapi.StateName{stateIdle, stateFinished, stateStopped} {
		set.Transitions = append(set.Transitions,
			connectorapi.Transition{From: from, To: stateReady, Verb: connectorapi.VerbSetPrinterReady})
	}

	for _, from := range []connectorapi.StateName{stateFinished, stateStopped} {
		set.Transitions = append(set.Transitions,
			connectorapi.Transition{From: from, To: stateIdle, Verb: VerbSetIdle},
			connectorapi.Transition{From: from, To: stateIdle},
		)
	}

	return set
}
