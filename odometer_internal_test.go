package u1

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// The cases below feed a four-head machine the frames Moonraker sends: the
// opening reading carries every field, and each one after it carries only
// what changed.

// printing is a frame of a print on the bed that has used this much filament.
func printing(used float64) string {
	return `{"print_stats": {"state": "printing", "filename": "two.gcode", "filament_used": ` +
		strconv.FormatFloat(used, 'f', -1, 64) + `}}`
}

// tracked is a reader of a machine with this many heads, and the tree its
// readings build.
type tracked struct {
	t      *testing.T
	reader *reader
	tree   map[string]json.RawMessage
}

func track(t *testing.T, count int) *tracked {
	t.Helper()

	return &tracked{t: t, reader: &reader{heads: heads{count: count}}, tree: map[string]json.RawMessage{}}
}

// read takes one frame and returns the odometer patches it wrote, by path.
func (k *tracked) read(body string) map[string]string {
	k.t.Helper()

	wrote := map[string]string{}

	for _, patch := range k.reader.patchesFrom(reading(body, k.t), time.Unix(0, 0)) {
		k.tree[patch.Path] = patch.Value

		id, member, ok := connectorapi.SplitToolPath(patch.Path)
		if ok && (member == connectorapi.OdometerE || member == connectorapi.OdometerID) {
			wrote[string(id)+"/"+member] = string(patch.Value)
		}
	}

	return wrote
}

// fed is each head's odometer as a reader of the tree parses it. A head with
// no reading, or with no id, fails the case.
func (k *tracked) fed() []float64 {
	k.t.Helper()

	tools := connectorapi.ReadTools(k.tree)
	out := make([]float64, k.reader.heads.count)

	for head := range out {
		tool := tools.Tools[connectorapi.HeadID(head)]
		if tool == nil || tool.OdometerE == nil || tool.OdometerID == nil {
			k.t.Fatalf("head %d has no odometer a reader can parse: %+v", head, tool)
		}

		out[head] = *tool.OdometerE
	}

	return out
}

func (k *tracked) want(fed ...float64) {
	k.t.Helper()

	got := k.fed()
	for head, want := range fed {
		if got[head] != want {
			k.t.Fatalf("the heads fed %v, want %v", got, fed)
		}
	}
}

// idle is the opening reading of a machine with nothing on the bed and this
// extruder active.
func idle(extruder string) string {
	return `{
		"print_stats": {"state": "standby", "filename": "", "filament_used": 0},
		"toolhead": {"extruder": "` + extruder + `"}
	}`
}

// Every head has a reading and an id from the first frame, the head that has
// fed nothing too: a reader takes its baseline from the reading before the
// print. The id is one a reader can parse.
func TestEveryHeadHasAnOdometerFromTheFirstReading(t *testing.T) {
	t.Parallel()

	held := track(t, 4)
	wrote := held.read(idle("extruder"))

	if len(wrote) != 8 {
		t.Fatalf("the first reading wrote %v, want a reading and an id for each of four heads", wrote)
	}

	held.want(0, 0, 0, 0)

	tools := connectorapi.ReadTools(held.tree)
	for head := range 4 {
		if id := *tools.Tools[connectorapi.HeadID(head)].OdometerID; id != held.reader.odometers.id || id <= 0 {
			t.Errorf("head %d has the id %d, and the session's is %d", head, id, held.reader.odometers.id)
		}
	}

	if again := held.read(`{"extruder": {"temperature": 31.5}}`); len(again) != 0 {
		t.Errorf("a reading that fed nothing wrote %v", again)
	}
}

// What filament_used grew by goes to the head that is active, and only that
// head is written: its reading, and the session's id beside it, so a reader
// that missed the id once has it again.
func TestGrowthIsCreditedToTheActiveHead(t *testing.T) {
	t.Parallel()

	held := track(t, 4)
	held.read(idle("extruder2"))
	held.read(printing(0))

	wrote := held.read(printing(12.5))
	id := strconv.FormatInt(held.reader.odometers.id, 10)
	if len(wrote) != 2 || wrote["2/"+connectorapi.OdometerE] != "12.5" || wrote["2/"+connectorapi.OdometerID] != id {
		t.Errorf("12.5 mm on head 2 wrote %v", wrote)
	}

	held.read(`{"print_stats": {"filament_used": 30.25}}`)
	held.want(0, 0, 30.25, 0)

	// The same figure again is no growth and no patch.
	if wrote = held.read(`{"print_stats": {"filament_used": 30.25}}`); len(wrote) != 0 {
		t.Errorf("a reading that did not grow wrote %v", wrote)
	}
}

// After a tool change the growth goes to the new head. The frame that names
// the new head credits its own growth to it, which is the inaccuracy
// odometer.go states: that growth was partly the old head's.
func TestAToolChangeMovesTheCredit(t *testing.T) {
	t.Parallel()

	held := track(t, 4)
	held.read(idle("extruder"))
	held.read(printing(0))
	held.read(printing(100))

	held.read(`{"toolhead": {"extruder": "extruder3"}, "print_stats": {"filament_used": 101}}`)
	held.want(100, 0, 0, 1)

	// Moonraker names the head only when it changes, so the next frames
	// carry none and still belong to head 3.
	held.read(printing(150))
	held.read(`{"toolhead": {"extruder": "extruder"}}`)
	held.read(printing(175))
	held.want(125, 0, 0, 50)
}

// Klipper starts filament_used again at zero for each print. The odometers do
// not go back and nothing negative is credited: the new figure is where the
// next growth is counted from.
func TestANewPrintStartsTheCountAndNotTheOdometers(t *testing.T) {
	t.Parallel()

	held := track(t, 4)
	held.read(idle("extruder1"))
	held.read(printing(0))
	held.read(printing(500))
	held.read(`{"print_stats": {"state": "complete"}}`)

	if wrote := held.read(`{"print_stats": {"state": "standby", "filename": "", "filament_used": 0}}`); len(wrote) != 0 {
		t.Errorf("the count starting again wrote %v", wrote)
	}

	held.want(0, 500, 0, 0)

	held.read(printing(0))
	held.read(printing(40))
	held.want(0, 540, 0, 0)

	// A machine that starts the count again in the frame that starts the
	// print, with some filament already through.
	held.read(`{"print_stats": {"state": "complete"}}`)
	held.read(printing(3))
	held.read(printing(13))
	held.want(0, 550, 0, 0)
}

// A fall with a print running and no new print named is still a reset when
// it is further than a retraction goes.
func TestAFallFurtherThanARetractionIsAReset(t *testing.T) {
	t.Parallel()

	held := track(t, 4)
	held.read(idle("extruder"))
	held.read(printing(0))
	held.read(printing(900))
	held.read(printing(0))
	held.read(printing(20))
	held.want(920, 0, 0, 0)
}

// Klipper takes a retraction off filament_used, so the figure dips and comes
// back. The filament that comes back was credited before it was pulled in.
func TestARetractionIsNotCreditedTwice(t *testing.T) {
	t.Parallel()

	held := track(t, 4)
	held.read(idle("extruder"))
	held.read(printing(0))
	held.read(printing(200))

	if wrote := held.read(printing(199.2)); len(wrote) != 0 {
		t.Errorf("a retraction wrote %v", wrote)
	}

	held.read(printing(200))
	held.want(200, 0, 0, 0)

	held.read(printing(201.5))
	held.want(201.5, 0, 0, 0)
}

// A session that begins under a print takes the figure it finds as its
// baseline: what was fed before it arrived is not this session's to credit.
func TestASessionThatBeginsMidPrintCreditsOnlyWhatFollows(t *testing.T) {
	t.Parallel()

	held := track(t, 4)
	held.read(`{
		"print_stats": {"state": "printing", "filename": "two.gcode", "filament_used": 2400, "total_duration": 900},
		"toolhead": {"extruder": "extruder3"}
	}`)
	held.want(0, 0, 0, 0)

	held.read(printing(2410))
	held.want(0, 0, 0, 10)
}

// With no head known to be active the growth is credited to nobody, and goes
// to the next head that is named.
func TestGrowthWithNoHeadKnownWaitsForOne(t *testing.T) {
	t.Parallel()

	held := track(t, 4)

	// An opening reading that names no extruder.
	held.read(`{"print_stats": {"state": "standby", "filename": "", "filament_used": 0}}`)
	held.read(printing(0))

	if wrote := held.read(printing(8)); len(wrote) != 0 {
		t.Errorf("growth with no head known wrote %v", wrote)
	}

	held.want(0, 0, 0, 0)

	held.read(`{"toolhead": {"extruder": "extruder1"}}`)
	held.want(0, 8, 0, 0)

	// A name that is no head of this machine leaves no head active again.
	held.read(`{"toolhead": {"extruder": "extruder7"}}`)
	held.read(printing(10))
	held.want(0, 8, 0, 0)

	held.read(`{"toolhead": {"extruder": "extruder2"}, "print_stats": {"filament_used": 11}}`)
	held.want(0, 8, 3, 0)
}

// A machine with one extruder never names a change of head, and its one head
// is the active one.
func TestOneHeadTakesEverything(t *testing.T) {
	t.Parallel()

	held := track(t, 1)
	held.read(`{"print_stats": {"state": "standby", "filename": "", "filament_used": 0}}`)
	held.read(printing(0))
	held.read(printing(64.125))
	held.want(64.125)
}

// The sum of many small differences is written to the micrometre, and not
// with the digits binary arithmetic leaves behind.
func TestAReadingIsRoundedToTheMicrometre(t *testing.T) {
	t.Parallel()

	held := track(t, 4)
	held.read(idle("extruder"))
	held.read(printing(0))

	var wrote map[string]string
	for step := 1; step <= 3; step++ {
		wrote = held.read(printing(float64(step) * 0.1))
	}

	if got := wrote["0/"+connectorapi.OdometerE]; got != "0.3" {
		t.Errorf("three steps of 0.1 mm were written as %s", got)
	}
}

// Two sessions have two ids, so a reader that finds the odometers back at
// zero after a reconnect reads a reset and not a stale reading.
func TestTheNextSessionHasAnotherID(t *testing.T) {
	t.Parallel()

	first, second := track(t, 4), track(t, 4)
	first.read(idle("extruder"))
	second.read(idle("extruder"))

	if first.reader.odometers.id == second.reader.odometers.id {
		t.Errorf("two sessions share the odometer id %d", first.reader.odometers.id)
	}
}
