package u1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// The inbound half: a U1 that dials this server, through the konnect plugin
// on the machine.
//
// What travels over the connection is Moonraker's own JSON-RPC, the other way
// round. The machine opens a websocket here, and konnect joins it to the
// Moonraker beside it. From then on this driver is the client, exactly as it
// is on a connection it dialled itself, so a machine that dials in and one
// that is dialled are read by the same code and report the same identity.
//
// The routes, relative to where the host mounts the driver:
//
//	POST /register          {"serial","model","firmware"} in, a code and a claim out
//	GET  /register?claim=   202 while nobody approved, then the token, once
//	GET  /ws                Authorization: Bearer <token>, upgraded to the tunnel
//
// See pairing.go for what the code, the claim and the token are.

const (
	routeRegister = "/register"
	routeTunnel   = "/ws"

	// registerBodyLimit bounds what a machine may send to register.
	registerBodyLimit = 4 << 10

	// identityFieldLimit bounds one thing a machine says about itself.
	identityFieldLimit = 64
)

var (
	_ connectorapi.Inbound          = (*Driver)(nil)
	_ connectorapi.Admits           = (*Driver)(nil)
	_ connectorapi.ReportsAdmission = (*Driver)(nil)
	_ connectorapi.ForgetsDevices   = (*Driver)(nil)
)

// Pending are the machines waiting for a person to approve them.
func (d *Driver) Pending() []connectorapi.DeviceRegistration { return d.pairings.Pending() }

// Approve lets one machine through.
func (d *Driver) Approve(ctx context.Context, code, by string) (connectorapi.DeviceRegistration, error) {
	return d.pairings.Approve(ctx, code, by)
}

// Reject forgets one registration.
func (d *Driver) Reject(ctx context.Context, code string) error { return d.pairings.Reject(ctx, code) }

// AdmitsOnArrival is false: a person approves every machine that dials in.
func (d *Driver) AdmitsOnArrival() bool { return false }

// ForgetDevice ends the pairing of a device a person removed.
func (d *Driver) ForgetDevice(_ context.Context, identity connectorapi.Identity, issuedBefore time.Time) error {
	return d.pairings.forget(identity.UnitUID, issuedBefore)
}

// Handler is the routes a machine dials.
func (d *Driver) Handler(arrivals connectorapi.Arrivals) (http.Handler, error) {
	mux := http.NewServeMux()

	mux.HandleFunc("POST "+routeRegister, d.handleRegister)
	mux.HandleFunc("GET "+routeRegister, d.handleClaim)
	mux.HandleFunc("GET "+routeTunnel, func(w http.ResponseWriter, r *http.Request) {
		d.handleTunnel(w, r, arrivals)
	})

	return mux, nil
}

// registerRequest is what a machine says about itself to register.
type registerRequest struct {
	Serial   string `json:"serial"`
	Model    string `json:"model"`
	Firmware string `json:"firmware"`
}

func (d *Driver) handleRegister(w http.ResponseWriter, r *http.Request) {
	var asked registerRequest

	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, registerBodyLimit)).Decode(&asked); err != nil {
		http.Error(w, "the registration is not readable", http.StatusBadRequest)

		return
	}

	serial := strings.ToUpper(strings.TrimSpace(asked.Serial))
	if serial == "" || len(serial) > identityFieldLimit ||
		len(asked.Model) > identityFieldLimit || len(asked.Firmware) > identityFieldLimit {
		http.Error(w, "a registration names the machine's serial", http.StatusBadRequest)

		return
	}

	code, claim, err := d.pairings.register(serial, strings.TrimSpace(asked.Model), strings.TrimSpace(asked.Firmware))

	switch {
	case errors.Is(err, errPairingFull):
		http.Error(w, err.Error(), http.StatusTooManyRequests)
	case err != nil:
		d.log.Error("a registration could not be kept", "error", err.Error())
		http.Error(w, "the registration could not be kept", http.StatusInternalServerError)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"code": code, "claim": claim})
	}
}

func (d *Driver) handleClaim(w http.ResponseWriter, r *http.Request) {
	token, err := d.pairings.claim(r.URL.Query().Get("claim"))

	switch {
	case errors.Is(err, errPairingPending):
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "pending"})
	case errors.Is(err, errPairingUnknown):
		http.Error(w, "no registration answers to that", http.StatusNotFound)
	case err != nil:
		d.log.Error("a token could not be kept", "error", err.Error())
		http.Error(w, "the token could not be kept", http.StatusInternalServerError)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"status": "approved", "token": token})
	}
}

// handleTunnel takes the connection of a paired machine and reads it as this
// driver reads a machine it dialled.
func (d *Driver) handleTunnel(w http.ResponseWriter, r *http.Request, arrivals connectorapi.Arrivals) {
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")

	paired, known := d.pairings.holder(strings.TrimSpace(token))
	if !bearer || !known {
		http.Error(w, "this machine is not paired with this server", http.StatusUnauthorized)

		return
	}

	conn, err := d.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	conn.SetReadLimit(maxFrameBytes)

	session := newSession(conn, d.timeout, d.live, d.log)

	if err = d.arrive(r.Context(), session, paired, arrivals); err != nil {
		d.log.Warn("a paired machine dialled in and was not taken",
			"serial", paired.Serial, "error", err.Error())

		closing := websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "not taken")
		_ = conn.WriteControl(websocket.CloseMessage, closing, time.Now().Add(time.Second))

		session.hangUp()
	}
}

// arrive runs the identity exchange over the tunnel, asks the host whether it
// takes the machine, and hands it the session.
func (d *Driver) arrive(
	ctx context.Context, session *Session, paired pairing, arrivals connectorapi.Arrivals,
) error {
	if err := session.identify(ctx); err != nil {
		return err
	}

	// The token says which machine was approved, and the Moonraker at the far
	// end says which machine it is. They have to agree, or a token taken off
	// one machine would let another in under its name.
	if reported := session.product.serial(); reported != paired.Serial {
		return fmt.Errorf("%w: the token is for %s and the machine says it is %q",
			connectorapi.ErrDeviceRefused, paired.Serial, reported)
	}

	identity := identityOf(connectorapi.Endpoint{}, session.reported, session.product, session.reader.cover.began)

	profile, err := arrivals.Admit(ctx, identity)
	if err != nil {
		return fmt.Errorf("the host did not admit the machine: %w", err)
	}

	resolved, err := session.settle(ctx, d.Baseline().Intersect(profile))
	if err != nil {
		return err
	}

	session.begin(identity, resolved)

	if err = arrivals.Arrived(ctx, session); err != nil {
		return fmt.Errorf("the host did not take the session: %w", err)
	}

	return nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
