package u1

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// A U1 that dials in pairs by code. The machine registers and is handed two
// things: a short code a person reads off the machine's page and approves on
// this server, and a long claim only the machine holds. Once a person has
// approved the code, the machine trades the claim for the token it dials with.
// The code alone gets nothing, so reading it off somebody's screen is not a
// way to become their printer.
//
// The table holds the digest of a claim and of a token, never either one.

const (
	// pendingLimit bounds how many registrations may wait for a person. The
	// route that makes one is open to anything that can reach the server.
	pendingLimit = 32

	// pendingLife is how long a registration waits before it is forgotten.
	pendingLife = 30 * time.Minute

	// codeLength is how many characters a person compares.
	codeLength = 8

	// secretBytes is the size of a claim and of a token before encoding.
	secretBytes = 32

	// stateFileMode keeps the table to the server's own user.
	stateFileMode = 0o600
)

// codeAlphabet leaves out the characters a person confuses: 0 and O, 1 and I.
const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// The errors the pairing routes answer with.
var (
	errPairingFull    = errors.New("snapmaker-u1: too many machines are waiting to be approved")
	errPairingUnknown = errors.New("snapmaker-u1: no registration answers to that")
	errPairingPending = errors.New("snapmaker-u1: nobody has approved that registration yet")
)

// pairing is one machine's registration, pending or approved.
type pairing struct {
	Code     string `json:"code"`
	Claim    string `json:"claim_sha256,omitempty"`
	Token    string `json:"token_sha256,omitempty"`
	Serial   string `json:"serial"`
	Model    string `json:"model,omitempty"`
	Firmware string `json:"firmware,omitempty"`
	Approved bool   `json:"approved"`
	By       string `json:"approved_by,omitempty"`
	// Created is when the machine registered, and Issued when it took its
	// token, both in seconds since the Unix epoch.
	Created int64 `json:"created"`
	Issued  int64 `json:"issued,omitempty"`
}

// unit is the identity a registration is for, in the spelling the session
// reports, so the host binds one device whether the machine dials or is
// dialled.
func (p pairing) unit() string { return unitPrefix + p.Serial }

func (p pairing) registration() connectorapi.DeviceRegistration {
	return connectorapi.DeviceRegistration{
		Code: p.Code, Fingerprint: p.unit(), Serial: p.Serial,
		Model: p.Model, Firmware: p.Firmware, Approved: p.Approved,
	}
}

// pairings is the registration table. path is where it is kept between two
// runs of the server, and empty keeps it in memory alone.
type pairings struct {
	mu   sync.Mutex
	path string
	rows []pairing
	now  func() time.Time
}

func newPairings(path string) (*pairings, error) {
	table := &pairings{path: path, now: time.Now}

	if path == "" {
		return table, nil
	}

	raw, err := os.ReadFile(path) //nolint:gosec // the path is the operator's own configuration.
	if errors.Is(err, os.ErrNotExist) {
		return table, nil
	}

	if err != nil {
		return nil, fmt.Errorf("%w: read state_file: %w", ErrInvalidConfig, err)
	}

	if len(raw) == 0 {
		return table, nil
	}

	if err = json.Unmarshal(raw, &table.rows); err != nil {
		return nil, fmt.Errorf("%w: state_file %s is not a pairing table: %w", ErrInvalidConfig, path, err)
	}

	return table, nil
}

// save writes the table beside its old copy and renames it into place, so a
// server stopped mid-write keeps the table it had. The caller holds the lock.
func (t *pairings) save() error {
	if t.path == "" {
		return nil
	}

	encoded, err := json.MarshalIndent(t.rows, "", "  ")
	if err != nil {
		return fmt.Errorf("snapmaker-u1: encode the pairing table: %w", err)
	}

	scratch := filepath.Join(filepath.Dir(t.path), "."+filepath.Base(t.path)+".tmp")
	if err = os.WriteFile(scratch, encoded, stateFileMode); err != nil {
		return fmt.Errorf("snapmaker-u1: write the pairing table: %w", err)
	}

	if err = os.Rename(scratch, t.path); err != nil {
		return fmt.Errorf("snapmaker-u1: keep the pairing table: %w", err)
	}

	return nil
}

// expire forgets registrations nobody approved in time. The caller holds the
// lock.
func (t *pairings) expire() {
	oldest := t.now().Add(-pendingLife).Unix()

	t.rows = slices.DeleteFunc(t.rows, func(row pairing) bool {
		return !row.Approved && row.Created < oldest
	})
}

// register opens a registration for one machine and returns the code a person
// approves and the claim the machine keeps. A machine that registers again
// replaces what it had pending, and keeps the token it already dials with
// until the new registration is approved.
func (t *pairings) register(serial, model, firmware string) (code, claim string, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expire()

	t.rows = slices.DeleteFunc(t.rows, func(row pairing) bool { return !row.Approved && row.Serial == serial })

	pending := 0

	for _, row := range t.rows {
		if !row.Approved {
			pending++
		}
	}

	if pending >= pendingLimit {
		return "", "", errPairingFull
	}

	code, claim = newCode(), newSecret()
	t.rows = append(t.rows, pairing{
		Code: code, Claim: digest(claim), Serial: serial, Model: model, Firmware: firmware,
		Created: t.now().Unix(),
	})

	return code, claim, t.save()
}

// claim trades a claim for a token, once, after a person approved the code.
// The token of an older registration of the same machine stops working here.
func (t *pairings) claim(claim string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expire()

	index := slices.IndexFunc(t.rows, func(row pairing) bool { return row.Claim != "" && same(row.Claim, digest(claim)) })
	if index < 0 {
		return "", errPairingUnknown
	}

	if !t.rows[index].Approved {
		return "", errPairingPending
	}

	token := newSecret()
	row := t.rows[index]
	row.Claim, row.Token, row.Issued = "", digest(token), t.now().Unix()

	t.rows = slices.DeleteFunc(t.rows, func(other pairing) bool {
		return other.Serial == row.Serial && other.Code != row.Code && other.Approved
	})

	if index = slices.IndexFunc(t.rows, func(other pairing) bool { return other.Code == row.Code }); index >= 0 {
		t.rows[index] = row
	}

	return token, t.save()
}

// holder is the machine a token was issued to.
func (t *pairings) holder(token string) (pairing, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	hashed := digest(token)

	for _, row := range t.rows {
		if row.Approved && row.Token != "" && same(row.Token, hashed) {
			return row, true
		}
	}

	return pairing{}, false
}

// Pending are the machines waiting for a person, oldest first.
func (t *pairings) Pending() []connectorapi.DeviceRegistration {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expire()

	out := []connectorapi.DeviceRegistration{}

	for _, row := range t.rows {
		if !row.Approved {
			out = append(out, row.registration())
		}
	}

	return out
}

// Approve lets one machine through. Its next poll is answered with the token
// it dials with.
func (t *pairings) Approve(_ context.Context, code, by string) (connectorapi.DeviceRegistration, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expire()

	index := t.indexOf(code)
	if index < 0 {
		return connectorapi.DeviceRegistration{}, connectorapi.ErrUnknownCode
	}

	t.rows[index].Approved, t.rows[index].By = true, by

	return t.rows[index].registration(), t.save()
}

// Reject forgets one registration and the token it held.
func (t *pairings) Reject(_ context.Context, code string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	index := t.indexOf(code)
	if index < 0 {
		return connectorapi.ErrUnknownCode
	}

	t.rows = slices.Delete(t.rows, index, index+1)

	return t.save()
}

// forget drops every registration of one machine made before a moment, so a
// device a person removed from the server cannot dial back in on its old
// token.
func (t *pairings) forget(unit string, before time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.rows = slices.DeleteFunc(t.rows, func(row pairing) bool {
		return row.unit() == unit && time.Unix(row.Created, 0).Before(before)
	})

	return t.save()
}

func (t *pairings) indexOf(code string) int {
	wanted := normalCode(code)

	return slices.IndexFunc(t.rows, func(row pairing) bool { return row.Code == wanted })
}

// normalCode is a code as the table spells it, from one a person typed.
func normalCode(code string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))
}

func newCode() string {
	raw := make([]byte, codeLength)
	_, _ = rand.Read(raw)

	for index, value := range raw {
		raw[index] = codeAlphabet[int(value)%len(codeAlphabet)]
	}

	return string(raw)
}

func newSecret() string {
	raw := make([]byte, secretBytes)
	_, _ = rand.Read(raw)

	return hex.EncodeToString(raw)
}

func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))

	return hex.EncodeToString(sum[:])
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
