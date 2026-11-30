package u1_test

import (
	"testing"

	u1 "github.com/hanzov69/pcl-u1-driver"
	"github.com/hanzov69/pcl-u1-driver/u1sim"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi/connectorapitest"
)

// TestContract runs the published conformance suite against this dialect.
//
// Connectable says the suite may dial the machine below. Declaring NoLoopback
// instead would turn off every assertion about the intersective ceiling, Do,
// State and Close, which is most of the suite.
//
// The machine is u1sim and not hardware, so what passes here is the
// client and the contract. Whether a field a real Moonraker sends is spelled
// the way this dialect reads it is not settled by any of it.
func TestContract(t *testing.T) {
	t.Parallel()

	connectorapitest.RunDriverContract(t, func(t *testing.T) connectorapitest.Subject {
		driver := u1.NewDriver(0)
		machine := startMachine(t, u1sim.U1())

		return connectorapitest.Subject{
			Driver:      driver,
			Endpoint:    connectorapi.Endpoint{Address: machine.Address()},
			Connectable: true,
			// The inbound half: one machine pairs, is approved, and dials in
			// through the relay konnect is on a real machine.
			Dial: func(t *testing.T, baseURL string) error {
				return dialIn(t, driver, baseURL, machine, u1sim.U1Serial)
			},
			SafeVerb: u1.VerbSendStateInfo,
		}
	})
}

// TestTheDialectIsRegistered proves the init function ran and the descriptor
// was accepted. A registration missing a mandatory field panics there, so a
// dialect that fails this one does not start a host either.
func TestTheDialectIsRegistered(t *testing.T) {
	t.Parallel()

	for _, descriptor := range connectorapi.Descriptors() {
		if descriptor.Name() == u1.Type.String() {
			return
		}
	}

	t.Fatalf("%s registered nothing, so no host can build it", u1.Type)
}

// startMachine runs one fake Moonraker host for the length of a case.
func startMachine(t *testing.T, opts u1sim.Options) *u1sim.Host {
	t.Helper()

	host, err := u1sim.Start(t.Context(), opts)
	if err != nil {
		t.Fatalf("start a fake Moonraker host: %v", err)
	}

	t.Cleanup(func() {
		if closeErr := host.Close(); closeErr != nil {
			t.Errorf("close the fake Moonraker host: %v", closeErr)
		}
	})

	return host
}
