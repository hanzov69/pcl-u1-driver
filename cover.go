package u1

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// The top cover of a U1 is an accessory: a hood with an air purifier in it,
// plugged into the machine by one cable. The firmware has no object for the
// hood itself. It has `purifier`, whose power_detected is the plug of that
// cable, and that is what the touchscreen goes by when it hides the exhaust
// and recirculation fans of a machine with no cover.
//
// So what is known is whether a cover is connected, not whether it is on the
// machine: a cover lifted off with its cable in still reads as connected.
const (
	objectPurifier       = "purifier"
	objectCirculationFan = "fan_generic circulation_fan"

	fieldPowerDetected = "power_detected"

	// topCoverPath is whether a top cover is connected, as true or false.
	topCoverPath = "/chamber/top_cover"

	// coveredModel is the model a U1 with a top cover connected reports. A
	// page chooses a machine's picture and prints its model by this word, so
	// it is how a cover shows on a page that has no reading for one.
	coveredModel = "U1 Top Cover"
)

// openArtwork is the picture of a U1 with no top cover.
//
//go:embed artwork-open.webp
var openArtwork []byte

// cover is what the machine said about its top cover. The zero value is a
// machine that said nothing, which is reported as a U1 and writes no path.
type cover struct {
	known     bool
	connected bool
}

func coverOf(raw json.RawMessage) cover {
	var connected bool
	if !present1(raw) || json.Unmarshal(raw, &connected) != nil {
		return cover{}
	}

	return cover{known: true, connected: connected}
}

// model is the model the cover makes of a U1.
func (c cover) model() string {
	if c.known && c.connected {
		return coveredModel
	}

	return defaultModel
}

// readCover asks the machine for its cover before it has an identity, since
// the answer is part of one. A machine with no purifier object, or a Moonraker
// that refuses the query, is one that said nothing.
func (s *Session) readCover(ctx context.Context) (cover, error) {
	var reply statusReply

	params := map[string]any{"objects": map[string]any{objectPurifier: []string{fieldPowerDetected}}}

	err := s.callSync(ctx, methodObjectsQuery, params, &reply)
	if err != nil {
		if errors.Is(err, ErrRefused) {
			return cover{}, nil
		}

		return cover{}, err
	}

	return coverOf(objectFields(reply.Status)[objectPurifier][fieldPowerDetected]), nil
}

// covers follows the cover through a session. The model was fixed when the
// session began, so a cover that is plugged in or pulled out afterwards makes
// the session one that names the wrong machine.
type covers struct {
	// began is the cover the session's identity was built from.
	began cover
	// now is the last reading.
	now cover
	// moved is called once, when the cover differs from began and no print is
	// on the bed. The session ends there, and the one that replaces it says
	// what the machine now is. A print is waited out: its row is named by this
	// session, and a cover is not worth a gap in it.
	moved func()
	told  bool
}

// append writes the cover and the fan it carries.
func (c *covers) append(
	out []connectorapi.StatePatch, objects map[string]map[string]json.RawMessage,
) []connectorapi.StatePatch {
	if read := coverOf(objects[objectPurifier][fieldPowerDetected]); read.known {
		c.now = read

		value := json.RawMessage("false")
		if read.connected {
			value = json.RawMessage("true")
		} else {
			// The recirculation fan went with the cover.
			out = append(out, removal(coverFanRPMPath))
		}

		out = append(out, connectorapi.StatePatch{Path: topCoverPath, Value: value})
	}

	// The second chamber fan is the cover's recirculation fan, the one of its
	// two with a tachometer.
	if c.now.known && c.now.connected {
		out = appendPresent(out, objects[objectCirculationFan]["rpm"], coverFanRPMPath)
	}

	return out
}

// settle ends the session over a cover that moved, once nothing is printing.
func (c *covers) settle(printing bool) {
	if c.told || printing || c.moved == nil || c.now == c.began {
		return
	}

	c.told = true
	c.moved()
}
