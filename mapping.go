package u1

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// Which head prints which filament of a file.
//
// A file is sliced for filaments numbered from 0, and its gcode says T0, T1
// and so on. A U1 does not take T<n> as head n: it keeps a table from the
// file's numbers to its heads, and its touchscreen fills that table before
// every print by matching what the file wants with what is loaded. A print
// started over Moonraker with the table untouched sends T<n> to head n, loaded
// or not.
//
// So a print started here is given the table first, the way the screen gives
// it: SET_PRINT_EXTRUDER_MAP for each filament the file uses, and
// SET_PRINT_USED_EXTRUDERS for the heads those land on, which is what the
// machine's start sequence heats and primes. The heads are the ones the caller
// names in tool_mapping, or with none named, the loaded heads that best match
// each filament's type and colour.
//
// The table is reported back at /gcode_tool_map, so a page reading the tool
// tree knows which head a T<n> of the running file is.

const (
	argToolMapping = "tool_mapping"

	// logicalLimit is the highest filament number the firmware's table has
	// a place for.
	logicalLimit = 31

	// untypedCost is what a head holding filament of no recorded type costs
	// over one of the right type: more than any colour difference, so it is
	// taken only when no head of the right type is free.
	untypedCost = 1 << 20
	// awayCost prefers the head a file was sliced for among equal matches.
	awayCost = 1
)

// sliced is one filament a file uses.
type sliced struct {
	index    int
	material string
	// rgb is rrggbb in lower case, or empty.
	rgb string
}

// used is the filaments a file prints with, from the slicer's own account of
// how much of each it uses. A file that gives no such account has none, and
// is started as it is.
func (m metadataReply) used() []sliced {
	var lengths []float64
	if json.Unmarshal(m.FilamentUsed, &lengths) != nil {
		return nil
	}

	var colors []string

	_ = json.Unmarshal(m.FilamentColors, &colors)

	types := strings.Split(m.FilamentType, ";")

	var out []sliced

	for index, length := range lengths {
		if length <= 0 || index > logicalLimit {
			continue
		}

		filament := sliced{index: index}
		if index < len(types) {
			filament.material = strings.TrimSpace(types[index])
		}

		if index < len(colors) {
			filament.rgb = rgbOf(colors[index])
		}

		out = append(out, filament)
	}

	return out
}

// rgbOf is the rrggbb of a colour written with or without a # and an alpha,
// or empty.
func rgbOf(colour string) string {
	colour = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(colour), "#"))
	if len(colour) != rgbDigits && len(colour) != rgbaDigits {
		return ""
	}

	if _, err := strconv.ParseUint(colour, 16, 32); err != nil {
		return ""
	}

	return colour[:rgbDigits]
}

// loaded is what the machine has on record for its heads.
type loaded struct {
	Types  []string `json:"filament_type"`
	Exists []bool   `json:"filament_exist"`
	Colors []string `json:"filament_color_rgba"`
}

func (l loaded) heads() int { return len(l.Exists) }

func (l loaded) material(head int) string {
	if head >= len(l.Types) || strings.EqualFold(l.Types[head], typeUnknown) {
		return ""
	}

	return strings.TrimSpace(l.Types[head])
}

// cost is how far a head's filament is from what a file wants, and whether
// the head can print it at all: it has to hold filament, of that type or of
// none on record.
func (l loaded) cost(want sliced, head int) (int, bool) {
	if head >= len(l.Exists) || !l.Exists[head] {
		return 0, false
	}

	cost := 0

	switch held := l.material(head); {
	case held == "":
		cost += untypedCost
	case want.material != "" && !strings.EqualFold(held, want.material):
		return 0, false
	}

	if head < len(l.Colors) {
		cost += colourDistance(want.rgb, rgbOf(l.Colors[head]))
	}

	if head != want.index {
		cost += awayCost
	}

	return cost, true
}

// colourDistance weighs the three channels the way the firmware's own
// matching does, by how strongly an eye reads each.
func colourDistance(a, b string) int {
	if a == "" || b == "" {
		return 0
	}

	const red, green, blue = 299, 587, 114

	total := 0

	for channel, weight := range []int{red, green, blue} {
		x, _ := strconv.ParseInt(a[channel*2:channel*2+2], 16, 32)
		y, _ := strconv.ParseInt(b[channel*2:channel*2+2], 16, 32)
		total += weight * int((x-y)*(x-y)) / 1000 //nolint:mnd // per-mille weights
	}

	return total * 2 //nolint:mnd // leaves room below one step for awayCost
}

// match gives every filament its own head at the least total cost. missing is
// the first filament no arrangement finds a head for.
func (l loaded) match(wanted []sliced) (heads map[int]int, missing *sliced) {
	best, bestCost := map[int]int(nil), -1
	taken := make([]bool, l.heads())
	current := map[int]int{}
	deepest := 0

	var place func(at, cost int)

	place = func(at, cost int) {
		deepest = max(deepest, at)

		if at == len(wanted) {
			if bestCost < 0 || cost < bestCost {
				bestCost = cost
				best = make(map[int]int, len(current))

				for filament, head := range current {
					best[filament] = head
				}
			}

			return
		}

		for head := range taken {
			step, fits := l.cost(wanted[at], head)
			if taken[head] || !fits {
				continue
			}

			taken[head] = true
			current[wanted[at].index] = head

			place(at+1, cost+step)

			taken[head] = false

			delete(current, wanted[at].index)
		}
	}

	place(0, 0)

	if best == nil && deepest < len(wanted) {
		return nil, &wanted[deepest]
	}

	return best, nil
}

// namedHeads reads tool_mapping: a JSON object from a filament number of the
// file to a head, both counted from 0 as gcode counts them. A head may be
// written as a one-item list, which is how Prusa's printers take theirs.
func namedHeads(raw string, heads int) (map[int]int, string) {
	const shape = `tool_mapping is a JSON object from a filament number to a head, such as {"0":2,"1":0}`

	var read map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &read) != nil || len(read) == 0 {
		return nil, shape
	}

	out := make(map[int]int, len(read))

	for key, value := range read {
		filament, err := strconv.Atoi(key)
		if err != nil || filament < 0 || filament > logicalLimit {
			return nil, shape
		}

		var head int
		if json.Unmarshal(value, &head) != nil {
			var list []int
			if json.Unmarshal(value, &list) != nil || len(list) != 1 {
				return nil, shape
			}

			head = list[0]
		}

		if head < 0 || head >= heads {
			return nil, "this printer has heads 0 to " + strconv.Itoa(heads-1) +
				", and tool_mapping names head " + strconv.Itoa(head)
		}

		out[filament] = head
	}

	return out, ""
}

// mapScript is the gcode that gives the machine its table for one print.
func mapScript(heads map[int]int) string {
	filaments := make([]int, 0, len(heads))
	for filament := range heads {
		filaments = append(filaments, filament)
	}

	sort.Ints(filaments)

	var (
		lines []string
		used  []int
	)

	for _, filament := range filaments {
		head := heads[filament]
		lines = append(lines, "SET_PRINT_EXTRUDER_MAP CONFIG_EXTRUDER="+strconv.Itoa(filament)+
			" MAP_EXTRUDER="+strconv.Itoa(head))

		used = append(used, head)
	}

	sort.Ints(used)

	names := make([]string, 0, len(used))

	for at, head := range used {
		if at == 0 || used[at-1] != head {
			names = append(names, strconv.Itoa(head))
		}
	}

	return strings.Join(lines, "\n") + "\nSET_PRINT_USED_EXTRUDERS EXTRUDERS=" + strings.Join(names, ",")
}

// assign works out the heads for one print and writes them to the machine.
// refusal is why the print cannot start, in words for the person starting it.
func (s *Session) assign(ctx context.Context, relative, named string) (refusal string, err error) {
	if !slices.Contains(s.objects, objectPrintTaskConfig) {
		return "", nil
	}

	var reply statusReply

	asked := map[string]any{"objects": map[string]any{
		objectPrintTaskConfig: []string{"filament_type", "filament_exist", "filament_color_rgba"},
	}}
	if err = s.rpc(ctx, methodObjectsQuery, asked, &reply); err != nil {
		return "", err
	}

	var record loaded

	_ = json.Unmarshal(reply.Status[objectPrintTaskConfig], &record)

	var heads map[int]int

	if named != "" {
		if heads, refusal = namedHeads(named, record.heads()); refusal != "" {
			return refusal, nil
		}
	} else {
		meta, metaErr := s.metadata(ctx, relative)
		if metaErr != nil {
			// A file the machine has no slicer details for is started as it is.
			return "", nil //nolint:nilerr // see above
		}

		wanted := meta.used()
		if len(wanted) == 0 {
			return "", nil
		}

		var missing *sliced
		if heads, missing = record.match(wanted); missing != nil {
			return missing.unplaced(), nil
		}
	}

	if _, err = s.rpcRaw(ctx, methodGcodeScript, map[string]any{"script": mapScript(heads)}); err != nil {
		var refused *refusedCall
		if errors.As(err, &refused) {
			return refused.message, nil
		}

		return "", err
	}

	return "", nil
}

// unplaced says which filament has no head.
func (f sliced) unplaced() string {
	what := "filament"
	if f.material != "" {
		what = f.material
	}

	return "this file prints with " + what + " as its filament " + strconv.Itoa(f.index+1) +
		", and no free head has it loaded. Load it, or name the heads with tool_mapping"
}

// appendToolMap writes which head each T<n> selects, when the machine says.
func appendToolMap(out []connectorapi.StatePatch, config map[string]json.RawMessage, heads int) []connectorapi.StatePatch {
	var table []int
	if json.Unmarshal(config["extruder_map_table"], &table) != nil {
		return out
	}

	for n := 0; n < len(table) && n < heads; n++ {
		if table[n] < 0 || table[n] >= heads {
			continue
		}

		out = appendText(out, connectorapi.GCodeToolMapPath(n), string(connectorapi.HeadID(table[n])))
	}

	return out
}
