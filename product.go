package u1

import (
	"encoding/json"
	"math"
	"strings"
)

// Snapmaker's Moonraker adds a product_info block to machine.system_info. It
// is where the machine says what it is: the factory serial, which the
// firmware reads from /oem/printer_data/.lava.sn, and the nozzle fitted to
// each head. A plain Moonraker has no such block, and every reading here is
// then empty.

// systemInfoReply is the part of machine.system_info this dialect reads.
type systemInfoReply struct {
	SystemInfo struct {
		ProductInfo productInfo `json:"product_info"`
	} `json:"system_info"`
}

// productInfo is the product_info block. The nozzles stay raw because a
// firmware has spelled them as numbers and as text.
type productInfo struct {
	MachineType     string            `json:"machine_type"`
	SerialNumber    string            `json:"serial_number"`
	DeviceName      string            `json:"device_name"`
	FirmwareVersion string            `json:"firmware_version"`
	NozzleDiameter  []json.RawMessage `json:"nozzle_diameter"`
}

// serial is the factory serial in upper case, and empty for a machine that
// reports none.
func (p productInfo) serial() string { return strings.ToUpper(strings.TrimSpace(p.SerialNumber)) }

// nozzleRounding is the reciprocal of the step a nozzle is rounded to. A
// nozzle is sold in hundredths of a millimetre.
const nozzleRounding = 100

// nozzles is the nozzle of each head in millimetres, indexed by head. A head
// whose entry this build cannot read is zero, which a caller takes as unknown.
func (p productInfo) nozzles() []float64 {
	out := make([]float64, len(p.NozzleDiameter))

	for head, raw := range p.NozzleDiameter {
		var number json.Number

		decoded := raw
		if text := klipperText(raw); text != "" {
			decoded = json.RawMessage(strings.TrimSpace(text))
		}

		if json.Unmarshal(decoded, &number) != nil {
			continue
		}

		value, err := number.Float64()
		if err != nil || value <= 0 || math.IsInf(value, 0) {
			continue
		}

		out[head] = math.Round(value*nozzleRounding) / nozzleRounding
	}

	return out
}
