package u1

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"math"
	"strconv"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// How much filament each head has fed.
//
// The tool tree has an odometer for each tool: odometer_e is the millimetres
// the tool has extruded since its odometers were last reset, and odometer_id
// changes at each reset. A reader takes the difference between two readings
// under one id as what was fed, and starts again when the id changes. Prusa's
// firmware counts both itself. Klipper counts neither: it has one figure for
// the whole print, print_stats.filament_used, and says which extruder is
// active in toolhead.extruder. So this driver makes the odometers up from
// those two. Each time filament_used has grown, the growth goes to the head
// that is active in that reading.
//
// What that costs:
//
//   - The growth between two readings goes wholly to the head that is active
//     at the later one. Around a tool change, up to one telemetry interval of
//     extrusion lands on the wrong head. Moonraker reports about four times a
//     second, so that is a fraction of a millimetre a tool change. The total
//     over all heads is not affected.
//   - Klipper counts filament_used only while a print runs. Filament fed by a
//     load, by the Extrude command or at the printer's screen is not in it,
//     and so is not on any odometer.
//   - The odometers live as long as the session. A session that ends, because
//     the server restarted or the connection dropped, takes them with it: the
//     next one starts every head at 0 under a new id, and what was fed while
//     nobody was connected is credited to nobody.

// odometerDecimals is how far a reading is rounded, as the reciprocal of the
// step: a micrometre of filament. The sum of many differences of binary
// fractions is otherwise a number like 152.30000000000004, which is no more
// exact and is a patch for every such digit.
const odometerDecimals = 1000

// retractionSlack is how far filament_used may fall, in millimetres, and
// still be the same count. See odometers.count.
const retractionSlack = 25

// odometerIDBits is how many bits of an odometer id are random. A reader
// takes the id through a float64, which holds a whole number exactly up to
// 2^53, so the id stays below that.
const odometerIDBits = 52

// odometers is the filament each head has fed in this session, and what it
// takes to work the next reading into it.
type odometers struct {
	// id is the odometer id of every head for this session, and 0 until the
	// first reading. It is random, so the next session's differs: a reader
	// then sees a reset, and not readings that went backwards.
	id int64
	// fed is the millimetres each head has fed, indexed by head. It only
	// grows.
	fed []float64
	// written is the reading last put in the tree for each head.
	written []float64

	// active is the head toolhead.extruder last named, and known is whether
	// it has named one this driver has.
	active int
	known  bool

	// last is the latest filament_used, and peak the highest one of the
	// count it belongs to. read is whether there has been one at all.
	last, peak float64
	read       bool

	// waiting is what was fed while no head was known to be active. It goes
	// to the next head that is.
	waiting float64
}

// appendOdometers works one reading into the odometers and writes the ones
// that moved. began is whether this reading started a print.
func (r *reader) appendOdometers(
	out []connectorapi.StatePatch, objects map[string]map[string]json.RawMessage, began bool,
) []connectorapi.StatePatch {
	o, heads := &r.odometers, r.heads.count
	if heads == 0 {
		return out
	}

	if len(o.fed) != heads {
		// The head count is fixed before the first reading of a session.
		o.fed, o.written = make([]float64, heads), make([]float64, heads)
	}

	o.follow(objects[objectToolhead]["extruder"], heads)
	o.count(objects[objectPrintStats]["filament_used"], began, r.prints.id != "")

	return o.appendMoved(out, heads)
}

// follow reads which head is active. Moonraker sends the name only when it
// changes, so a reading without one leaves the head that was active. A name
// that is not a head of this machine leaves no head active, and what is fed
// meanwhile waits: crediting it to a guess would put it on a spool that did
// not feed it.
func (o *odometers) follow(extruder json.RawMessage, heads int) {
	if heads == 1 {
		// One head is always the active one. See toolPatches.
		o.active, o.known = 0, true

		return
	}

	if len(extruder) == 0 {
		return
	}

	tool, named := toolOf(klipperText(extruder))
	o.active, o.known = tool, named && tool < heads
}

// count takes one filament_used and credits what it grew by.
//
// The first reading of a session is where the count stood when this driver
// arrived, so it credits nothing. It is the baseline.
//
// A reading lower than the one before is one of two things. Klipper sets the
// figure to zero for each new print, and that is a reset: the reading is the
// new baseline, and nothing negative is credited. But Klipper also takes a
// retraction off the figure (print_stats adds the change of the E position,
// whichever way it went), so during a print it dips by the retraction and
// comes back. Taking each dip as a new baseline would credit every retraction
// a second time when the filament is pushed back. So within one count only
// growth past the highest reading so far is credited.
//
// The two are told apart by what else is known. A reading that starts a
// print, a fall while nothing is printing, and a fall further than any
// retraction are a reset. Any other fall is a retraction.
func (o *odometers) count(raw json.RawMessage, began, printing bool) {
	var used float64

	carried := present1(raw) && json.Unmarshal(raw, &used) == nil
	if carried {
		o.last = used
	}

	switch {
	case !o.read:
		o.read, o.peak = carried, o.last
	case began, carried && used < o.peak && (!printing || o.peak-used > retractionSlack):
		o.peak = o.last
	case carried && used > o.peak:
		o.waiting += used - o.peak
		o.peak = used
	}

	if o.known && o.waiting > 0 {
		o.fed[o.active] += o.waiting
		o.waiting = 0
	}
}

// appendMoved writes the odometers that are not in the tree yet. The first
// reading writes the id and a reading for every head, also for a head that
// has fed nothing: a reader needs a reading from before the print to take a
// difference from. After that a head is written only when its reading moved.
//
// The id goes with every reading and not once a session. The session drops
// its oldest patch when the host falls behind, and a reader that never got
// this session's id would hold the last session's against readings that
// start again from zero: it would take them for stale and count nothing
// until they passed where the last session ended. Sent beside each reading,
// a dropped id is made good by the next one.
func (o *odometers) appendMoved(out []connectorapi.StatePatch, heads int) []connectorapi.StatePatch {
	first := o.id == 0
	if first {
		o.id = newOdometerID()
	}

	for head := range heads {
		id := connectorapi.HeadID(head)

		reading := math.Round(o.fed[head]*odometerDecimals) / odometerDecimals
		if !first && reading == o.written[head] {
			continue
		}

		out = append(out, connectorapi.StatePatch{
			Path:  connectorapi.ToolPath(id, connectorapi.OdometerID),
			Value: json.RawMessage(strconv.FormatInt(o.id, 10)),
		})

		o.written[head] = reading
		out = appendNumber(out, connectorapi.ToolPath(id, connectorapi.OdometerE), reading)
	}

	return out
}

// newOdometerID is an id for the odometers of one session: a random whole
// number above zero.
func newOdometerID() int64 {
	var raw [8]byte

	_, _ = rand.Read(raw[:])

	return int64(binary.BigEndian.Uint64(raw[:])>>(64-odometerIDBits)) + 1 //nolint:gosec // 52 bits fit.
}
