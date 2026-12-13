package scada

import (
	"encoding/json"
	"math"
	"sort"
)

func positionBindingParams(raw json.RawMessage) bool {
	object, err := uniqueObject(raw)
	if err != nil || len(object) != 1 {
		return false
	}
	var entries []json.RawMessage
	if json.Unmarshal(object["ranges"], &entries) != nil || len(entries) == 0 || len(entries) > 64 {
		return false
	}
	bounds := make([][2]float64, 0, len(entries))
	bounded := func(raw json.RawMessage, limit float64) (float64, bool) {
		var v float64
		valid := len(raw) > 0 && string(raw) != "null" && json.Unmarshal(raw, &v) == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= limit
		return v, valid
	}
	for _, input := range entries {
		r, e := uniqueObject(input)
		if e != nil || len(r) != 4 {
			return false
		}
		lo, loOK := bounded(r["min"], 1e12)
		hi, hiOK := bounded(r["max"], 1e12)
		_, dxOK := bounded(r["dx"], 4096)
		_, dyOK := bounded(r["dy"], 4096)
		if !loOK || !hiOK || lo >= hi || !dxOK || !dyOK {
			return false
		}
		bounds = append(bounds, [2]float64{lo, hi})
	}
	sort.Slice(bounds, func(i, j int) bool { return bounds[i][0] < bounds[j][0] })
	for i := 1; i < len(bounds); i++ {
		if bounds[i][0] < bounds[i-1][1] {
			return false
		}
	}
	return true
}
