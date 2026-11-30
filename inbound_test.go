package u1_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	u1 "github.com/hanzov69/pcl-u1-driver"
	"github.com/hanzov69/pcl-u1-driver/u1sim"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// host is the least a host does for an inbound driver: it admits every
// machine with the whole baseline and keeps the sessions it is handed.
type host struct {
	baseline connectorapi.Set

	mu       sync.Mutex
	sessions []connectorapi.Session
	arrived  chan connectorapi.Session
}

func newHost(baseline connectorapi.Set) *host {
	return &host{baseline: baseline, arrived: make(chan connectorapi.Session, 4)}
}

func (h *host) Admit(context.Context, connectorapi.Identity) (connectorapi.Set, error) {
	return h.baseline.Clone(), nil
}

func (h *host) Arrived(_ context.Context, session connectorapi.Session) error {
	h.mu.Lock()
	h.sessions = append(h.sessions, session)
	h.mu.Unlock()

	h.arrived <- session

	return nil
}

// mount serves a driver's inbound routes under a prefix, as a host does.
func mount(t *testing.T, driver *u1.Driver) (*host, string) {
	t.Helper()

	taking := newHost(driver.Baseline())

	handler, err := driver.Handler(taking)
	require.NoError(t, err)

	const prefix = "/connectors/u1"

	mux := http.NewServeMux()
	mux.Handle(prefix+"/", http.StripPrefix(prefix, handler))

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return taking, server.URL + prefix
}

// register is the first call a machine makes.
func register(t *testing.T, baseURL, serial string) (code, claim string) {
	t.Helper()

	body, err := json.Marshal(map[string]string{"serial": serial, "model": "U1", "firmware": "2.0.0"})
	require.NoError(t, err)

	response, err := http.Post(baseURL+"/register", "application/json", bytes.NewReader(body))
	require.NoError(t, err)

	defer func() { _ = response.Body.Close() }()

	require.Equal(t, http.StatusOK, response.StatusCode)

	var answer map[string]string
	require.NoError(t, json.NewDecoder(response.Body).Decode(&answer))

	return answer["code"], answer["claim"]
}

// claim is the poll a machine makes until a person approved its code.
func claim(t *testing.T, baseURL, held string) (status int, token string) {
	t.Helper()

	response, err := http.Get(baseURL + "/register?claim=" + held)
	require.NoError(t, err)

	defer func() { _ = response.Body.Close() }()

	raw, err := io.ReadAll(response.Body)
	require.NoError(t, err)

	var answer map[string]string
	_ = json.Unmarshal(raw, &answer)

	return response.StatusCode, answer["token"]
}

// relay is what konnect is on a real machine: it dials the server with the
// token and joins that connection to the Moonraker beside it.
func relay(t *testing.T, baseURL, token string, machine *u1sim.Host) error {
	t.Helper()

	header := http.Header{"Authorization": {"Bearer " + token}}

	up, response, err := websocket.DefaultDialer.DialContext(
		t.Context(), "ws"+strings.TrimPrefix(baseURL, "http")+"/ws", header)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}

	if err != nil {
		if response != nil {
			return fmt.Errorf("the server answered %d: %w", response.StatusCode, err)
		}

		return err
	}

	down, response, err := websocket.DefaultDialer.DialContext(
		t.Context(), "ws://"+machine.Address()+"/websocket", nil)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}

	if err != nil {
		_ = up.Close()

		return err
	}

	joined := &tunnel{up: up, down: down, machine: "http://" + machine.Address(), plain: plainRelay(t)}

	go joined.fromServer()
	go joined.fromMachine()

	t.Cleanup(func() { _, _ = up.Close(), down.Close() })

	return nil
}

// dialIn pairs one machine and brings it in, start to finish.
func dialIn(t *testing.T, driver *u1.Driver, baseURL string, machine *u1sim.Host, serial string) error {
	t.Helper()

	code, held := register(t, baseURL, serial)

	if _, err := driver.Approve(t.Context(), code, "operator"); err != nil {
		return err
	}

	status, token := claim(t, baseURL, held)
	if status != http.StatusOK || token == "" {
		return fmt.Errorf("an approved claim answered %d", status)
	}

	return relay(t, baseURL, token, machine)
}

func await(t *testing.T, taking *host) connectorapi.Session {
	t.Helper()

	select {
	case session := <-taking.arrived:
		t.Cleanup(func() { _ = session.Close() })

		return session
	case <-time.After(settle):
		t.Fatal("no session arrived")

		return nil
	}
}

// TestAMachineThatDialsInIsTheMachineThatIsDialled is the point of the
// inbound half. The identity and the tool tree are the ones the outbound half
// reports for the same machine, so the host holds one device either way.
func TestAMachineThatDialsInIsTheMachineThatIsDialled(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	driver := u1.NewDriver(0)
	taking, baseURL := mount(t, driver)

	require.NoError(t, dialIn(t, driver, baseURL, machine, u1sim.U1Serial))

	session := await(t, taking)
	dialled := connect(t, machine)

	require.Equal(t, dialled.Identity(), session.Identity())
	require.Equal(t, "snapmaker-u1:"+u1sim.U1Serial, session.Identity().UnitUID)

	collect(t, session, map[string]string{
		"/tool_count": `4`,
		"/tools/3/material_package_instance/package/material/abbreviation": `"PETG"`,
		"/build_volume/x": `270`,
	})

	result, err := session.Do(t.Context(), connectorapi.Command{
		Verb: u1.VerbBedTarget, Args: map[string]string{"bed_temperature": "60"},
	})
	require.NoError(t, err)
	require.True(t, result.OK)
	require.Contains(t, machine.Scripts(), "SET_HEATER_TEMPERATURE HEATER=heater_bed TARGET=60")
}

// TestACodeAloneGetsNothing walks the pairing. Nobody is let in before a
// person approves, the code is not the secret, and a claim is spent once.
func TestACodeAloneGetsNothing(t *testing.T) {
	t.Parallel()

	driver := u1.NewDriver(0)
	_, baseURL := mount(t, driver)

	code, held := register(t, baseURL, u1sim.U1Serial)

	pending := driver.Pending()
	require.Len(t, pending, 1)
	require.Equal(t, code, pending[0].Code)
	require.Equal(t, "snapmaker-u1:"+u1sim.U1Serial, pending[0].Fingerprint)

	status, _ := claim(t, baseURL, held)
	require.Equal(t, http.StatusAccepted, status, "a machine nobody approved was given a token")

	status, _ = claim(t, baseURL, code)
	require.Equal(t, http.StatusNotFound, status, "the code a person reads worked as the claim")

	_, err := driver.Approve(t.Context(), "NOSUCHCD", "operator")
	require.ErrorIs(t, err, connectorapi.ErrUnknownCode)

	_, err = driver.Approve(t.Context(), strings.ToLower(code[:4])+"-"+code[4:], "operator")
	require.NoError(t, err, "a code typed with a hyphen in lower case was not found")
	require.Empty(t, driver.Pending())

	status, token := claim(t, baseURL, held)
	require.Equal(t, http.StatusOK, status)
	require.NotEmpty(t, token)

	status, _ = claim(t, baseURL, held)
	require.Equal(t, http.StatusNotFound, status, "a claim was traded for a token twice")
}

// TestATokenIsForOneMachine refuses a tunnel that does not hold a token, and
// one whose Moonraker is another machine than the token was approved for.
func TestATokenIsForOneMachine(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	driver := u1.NewDriver(0)
	taking, baseURL := mount(t, driver)

	err := relay(t, baseURL, "not-a-token", machine)
	require.ErrorContains(t, err, "401")

	require.NoError(t, dialIn(t, driver, baseURL, machine, "SOMEBODY-ELSES-U1"))

	select {
	case <-taking.arrived:
		t.Fatal("a machine arrived on a token approved for another serial")
	case <-time.After(300 * time.Millisecond):
	}
}

// TestAPairingOutlivesTheServer keeps the table in state_file. A machine a
// person approved dials back in after a restart without pairing again, and a
// device a person removed does not.
func TestAPairingOutlivesTheServer(t *testing.T) {
	t.Parallel()

	machine := startMachine(t, u1sim.U1())
	config, err := json.Marshal(map[string]string{"state_file": filepath.Join(t.TempDir(), "u1.json")})
	require.NoError(t, err)

	build := func() *u1.Driver {
		built, buildErr := u1.New(connectorapi.Spec{Config: config})
		require.NoError(t, buildErr)

		driver, ok := built.(*u1.Driver)
		require.True(t, ok)

		return driver
	}

	first := build()
	_, baseURL := mount(t, first)
	code, held := register(t, baseURL, u1sim.U1Serial)

	_, err = first.Approve(t.Context(), code, "operator")
	require.NoError(t, err)

	_, token := claim(t, baseURL, held)
	require.NotEmpty(t, token)

	second := build()
	taking, baseURL := mount(t, second)

	require.NoError(t, relay(t, baseURL, token, machine))

	session := await(t, taking)

	require.NoError(t, second.ForgetDevice(t.Context(), session.Identity(), time.Now().Add(time.Hour)))

	third := build()
	_, baseURL = mount(t, third)

	err = relay(t, baseURL, token, machine)
	require.Error(t, err)
	require.False(t, errors.Is(err, context.Canceled))
	require.ErrorContains(t, err, "401", "a removed device dialled back in on its old token")
}
