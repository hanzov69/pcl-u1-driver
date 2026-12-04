// Package u1 is the dialect of a Snapmaker U1, a four-head tool changer that
// runs Snapmaker's fork of Klipper behind Moonraker. It is outbound: the
// server dials the address in the endpoint list. One websocket has the
// identity exchange, the subscription and every command, as JSON-RPC 2.0.
//
// It began as the Moonraker example driver of prusa-connect
// (examples/adapters/moonraker, created by Prusa Research a.s.) and adds what
// a U1 says that a plain Klipper machine does not:
//
//   - the factory serial and the nozzle of each head, from the product_info
//     block Snapmaker's Moonraker adds to machine.system_info
//   - the filament in each head and its colour, from the print_task_config
//     object, which is what the touchscreen shows
//
// The driver ships no profiles. What the machine lists under
// printer.objects.list narrows the baseline, and the heater bounds are the
// machine's own.
//
// The endpoint options override what the machine reports:
//
//	vendor    who made the machine. Empty reports "Snapmaker"
//	model     the model name. Empty reports "U1"
//	serial    the serial number. Empty reports the factory serial
//	unit_uid  the stable identity. Empty derives one from the serial, and
//	          from the address for a machine that reports no serial
package u1

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/extension"
)

// Type is the value of a connector's `type` in configuration that selects this
// driver.
const Type connectorapi.TypeName = "snapmaker-u1"

// defaultPort is where Moonraker listens by default.
const defaultPort = "7125"

// websocketPath is where Moonraker serves its JSON-RPC API. An address that
// names a path keeps it, for a machine behind a reverse proxy.
const websocketPath = "/websocket"

const (
	// defaultTimeout bounds one call to the machine. The subscription is
	// bounded by the read deadline.
	defaultTimeout = 10 * time.Second

	// patchBacklog bounds how many state patches may wait for the host.
	patchBacklog = 256

	// maxFrameBytes bounds one websocket frame. The configuration dump is the
	// largest thing Moonraker sends.
	maxFrameBytes = 1 << 21
)

// The errors this driver reports. Callers inspect them with errors.Is.
var (
	// ErrInvalidConfig reports a config block or an address this driver cannot
	// act on.
	ErrInvalidConfig = errors.New("snapmaker-u1: invalid configuration")
	// ErrUnreachable reports a machine that did not answer.
	ErrUnreachable = errors.New("snapmaker-u1: the machine did not answer")
	// ErrRefused reports a machine that answered a call with a JSON-RPC error
	// during the identity exchange, so no session was built.
	ErrRefused = errors.New("snapmaker-u1: the machine refused a call")
)

//nolint:gochecknoinits // registration has to happen before main; the host reaches it through a blank import.
func init() { connectorapi.Register(Type, doc(), New, dialect()) }

// dialect describes the machine of this driver to a page that adds one.
//
// The core names only Prusa models, so this driver declares the U1's row: a
// name, a vendor and a drawing. ToolChanger makes a page draw a row per head.
func dialect() connectorapi.Dialect {
	return connectorapi.Dialect{
		Brands: []string{defaultVendor},
		Needs:  connectorapi.NeedsAddress,
		// Two rows for one machine: a page chooses a picture and prints a
		// model by this word, and a U1 with its top cover connected is told
		// from one without by nothing else a page reads. See cover.go.
		Models: []connectorapi.DeviceModel{{
			Model:       defaultModel,
			DisplayName: "Snapmaker U1",
			Vendor:      defaultVendor,
			ToolChanger: true,
			Artwork:     connectorapi.Artwork{MediaType: connectorapi.ArtworkWebP, Bytes: openArtwork},
			Slicer:      slicerModel,
		}, {
			Model:       coveredModel,
			DisplayName: "Snapmaker U1 with top cover",
			Vendor:      defaultVendor,
			ToolChanger: true,
			Artwork:     connectorapi.Artwork{MediaType: connectorapi.ArtworkWebP, Bytes: artwork},
			Slicer:      slicerModel,
		}},
		States: states(),
	}
}

// artwork is the picture of a U1 under its top cover: a cut-out on a
// transparent background. The one without the cover is in cover.go.
//
//go:embed artwork.webp
var artwork []byte

// doc is what the published extension reference says about this driver.
func doc() extension.Doc {
	return extension.Doc{
		Summary: "A Snapmaker U1 reached through its Moonraker, over one JSON-RPC websocket.",
		Description: "The host dials the address the endpoint list holds, asks Moonraker what the machine " +
			"is, and subscribes to the Klipper objects it reads telemetry from. The four heads, the " +
			"nozzle of each, and the filament and colour loaded in each are reported as the machine " +
			"reports them. The serial is the factory serial. The endpoint options vendor, model, " +
			"serial and unit_uid override what the machine says.",
		Version:   "0.1.0",
		Contract:  connectorapi.Contract,
		Stability: extension.StabilityExperimental,
		Options: []extension.Option{
			{
				Key:     "timeout",
				Type:    extension.OptionDuration,
				Default: "10s",
				Summary: "How long one call to the machine may take before it is abandoned.",
			},
			{
				Key:     "state_file",
				Type:    extension.OptionString,
				Summary: "The file that keeps the machines paired with this server. Empty forgets them at a restart.",
			},
		},
	}
}

// Config is what an operator writes under a connector's `config` block.
type Config struct {
	// Timeout bounds one call to the machine, as time.ParseDuration reads a
	// duration.
	Timeout string `json:"timeout,omitempty"`
	// StateFile is where the machines paired with this server are kept
	// between two runs of it. Empty keeps them in memory, and every machine
	// that dials in then pairs again after a restart.
	StateFile string `json:"state_file,omitempty"`
}

// Driver is the connectorapi.Outbound this package registers. It has no
// per-machine state. That is on the Session built for each machine.
type Driver struct {
	timeout time.Duration
	live    liveness
	dialer  *websocket.Dialer
	log     *slog.Logger

	// The inbound half. See inbound.go.
	upgrader *websocket.Upgrader
	pairings *pairings
}

var _ connectorapi.Outbound = (*Driver)(nil)

// New builds a Driver from its spec. It is the connectorapi.Factory for Type.
func New(spec connectorapi.Spec) (connectorapi.Driver, error) {
	var cfg Config
	if err := spec.DecodeConfig(&cfg); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}

	timeout := defaultTimeout

	if cfg.Timeout != "" {
		parsed, err := time.ParseDuration(cfg.Timeout)
		if err != nil {
			return nil, fmt.Errorf("%w: timeout: %w", ErrInvalidConfig, err)
		}

		if parsed <= 0 {
			return nil, fmt.Errorf("%w: timeout must be positive, and it is %s", ErrInvalidConfig, parsed)
		}

		timeout = parsed
	}

	driver := newDriver(timeout, liveness{})
	if spec.Logger != nil {
		driver.log = spec.Logger
	}

	table, err := newPairings(cfg.StateFile)
	if err != nil {
		return nil, err
	}

	driver.pairings = table

	return driver, nil
}

// NewDriver returns a driver with the given call timeout. Zero or less means
// the default.
func NewDriver(timeout time.Duration) *Driver { return newDriver(timeout, liveness{}) }

// newDriver also takes the liveness numbers, so a test can shorten them.
func newDriver(timeout time.Duration, live liveness) *Driver {
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	return &Driver{
		timeout: timeout,
		live:    live.orShipping(),
		dialer: &websocket.Dialer{
			HandshakeTimeout: timeout,
			ReadBufferSize:   readBufferBytes,
			WriteBufferSize:  writeBufferBytes,
		},
		log: slog.New(slog.DiscardHandler),
		upgrader: &websocket.Upgrader{
			HandshakeTimeout: timeout,
			ReadBufferSize:   readBufferBytes,
			WriteBufferSize:  writeBufferBytes,
			// The machine is not a browser, and the token is what admits it.
			CheckOrigin: func(*http.Request) bool { return true },
		},
		pairings: &pairings{now: time.Now},
	}
}

// The websocket buffers of one connection, at the library's defaults. A
// larger frame is read in several passes.
const (
	readBufferBytes  = 4096
	writeBufferBytes = 4096
)

// Baseline is what this driver can do, for any U1. It returns a
// fresh set each time. The two temperature ceilings are the highest any
// Klipper configuration uses. Connect narrows them to the machine's own
// min_temp and max_temp.
func (d *Driver) Baseline() connectorapi.Set { return baseline() }

// Connect dials the machine, runs the identity exchange and the live probe,
// and returns a session. profile is what the host offers. The driver and the
// machine can only narrow it, so each merge is an intersection.
func (d *Driver) Connect(
	ctx context.Context, endpoint connectorapi.Endpoint, profile connectorapi.Set,
) (connectorapi.Session, error) {
	target, err := websocketURL(endpoint.Address)
	if err != nil {
		return nil, err
	}

	conn, response, err := d.dialer.DialContext(ctx, target, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrUnreachable, target, err)
	}

	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}

	conn.SetReadLimit(maxFrameBytes)

	session := newSession(conn, d.timeout, d.live, d.log)
	session.httpBase = httpBase(target)

	resolved, err := session.handshake(ctx, d.Baseline().Intersect(profile))
	if err != nil {
		session.hangUp()

		return nil, err
	}

	session.begin(identityOf(endpoint, session.reported, session.product, session.reader.cover.began), resolved)

	return session, nil
}

// identityOf builds the identity. An endpoint option wins, then what the
// machine reports, then what every U1 is.
func identityOf(
	endpoint connectorapi.Endpoint, reported printerInfo, product productInfo, covered cover,
) connectorapi.Identity {
	serial := endpoint.Options[optionSerial]
	if serial == "" {
		serial = product.serial()
	}

	unit := endpoint.Options[optionUnitUID]

	switch {
	case unit != "":
	case serial != "":
		// The serial and not the address: a U1 takes its address from DHCP,
		// and one that came back on another address is the same machine.
		unit = unitPrefix + serial
	default:
		unit = unitPrefix + endpoint.Address
	}

	model := endpoint.Options[optionModel]
	if model == "" {
		model = covered.model()
	}

	vendor := endpoint.Options[optionVendor]
	if vendor == "" {
		vendor = defaultVendor
	}

	firmware := reported.SoftwareVersion
	if firmware == "" {
		firmware = product.FirmwareVersion
	}

	return connectorapi.Identity{
		Vendor:   vendor,
		Model:    model,
		Firmware: connectorapi.NewFirmwareLabel(firmware),
		Serial:   serial,
		UnitUID:  unit,
	}
}

// The endpoint options this dialect reads, and what it reports when one is
// absent.
const (
	optionVendor  = "vendor"
	optionModel   = "model"
	optionSerial  = "serial"
	optionUnitUID = "unit_uid"

	// defaultVendor is who makes the machine.
	defaultVendor = "Snapmaker"

	// defaultModel is the model every machine of this dialect reports unless
	// an operator named another. It is the spelling of the row in dialect.
	defaultModel = "U1"

	// unitPrefix keeps a derived identity from colliding with one an operator
	// wrote.
	unitPrefix = "snapmaker-u1:"
)

// slicerModel is the names a slicer finds the U1's printer preset by. Both
// rows carry it: a top cover changes the picture and not the preset.
//
//nolint:gochecknoglobals // a fixed value, read-only.
var slicerModel = connectorapi.SlicerModel{Model: "U1"}

// websocketURL turns a bare host, a host and port, or a URL into the URL
// Moonraker serves. A URL keeps its path, for a machine behind a proxy.
func websocketURL(address string) (string, error) {
	trimmed := strings.TrimSpace(address)
	if trimmed == "" {
		return "", fmt.Errorf("%w: the endpoint names no address", ErrInvalidConfig)
	}

	if !strings.Contains(trimmed, "://") {
		return "ws://" + withPort(trimmed) + websocketPath, nil
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: %q is not an address: %w", ErrInvalidConfig, address, err)
	}

	switch parsed.Scheme {
	case "ws", "http":
		parsed.Scheme = "ws"
	case "wss", "https":
		parsed.Scheme = "wss"
	default:
		return "", fmt.Errorf("%w: %q names the scheme %q, and this dialect speaks http, https, ws and wss",
			ErrInvalidConfig, address, parsed.Scheme)
	}

	if parsed.Host == "" {
		return "", fmt.Errorf("%w: %q names no host", ErrInvalidConfig, address)
	}

	if parsed.Path == "" || parsed.Path == "/" {
		parsed.Path = websocketPath
	}

	return parsed.String(), nil
}

// httpBase is where Moonraker serves HTTP, from where it serves its
// websocket: the same host and port, and the path the websocket's sits under.
func httpBase(websocketTarget string) string {
	parsed, err := url.Parse(websocketTarget)
	if err != nil {
		return ""
	}

	parsed.Scheme = map[string]string{"ws": "http", "wss": "https"}[parsed.Scheme]
	parsed.Path = strings.TrimSuffix(parsed.Path, websocketPath)

	return strings.TrimSuffix(parsed.String(), "/")
}

// withPort adds Moonraker's default port to a host that names none.
func withPort(host string) string {
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}

	return net.JoinHostPort(host, defaultPort)
}

// decodeResult reads one JSON-RPC result. The error names the call.
func decodeResult(method string, result json.RawMessage, into any) error {
	if err := json.Unmarshal(result, into); err != nil {
		return fmt.Errorf("%w: the answer to %s is not readable: %w", ErrUnreachable, method, err)
	}

	return nil
}
