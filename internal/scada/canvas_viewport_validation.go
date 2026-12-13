package scada

import (
	"encoding/json"
	"errors"
)

// Missing viewport settings use the viewer's explicit defaults; supplied null,
// empty or non-string values must not silently become those defaults.
func validateCanvasViewportPresence(raw []byte) error {
	var envelope struct {
		Canvas map[string]json.RawMessage `json:"canvas"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return err
	}
	for _, field := range []string{"fit", "align", "overflow"} {
		value, present := envelope.Canvas[field]
		if !present {
			continue
		}
		var text string
		if json.Unmarshal(value, &text) != nil || text == "" {
			return errors.New("invalid canvas viewport settings")
		}
	}
	return nil
}
