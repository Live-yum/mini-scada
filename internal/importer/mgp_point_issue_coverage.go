package importer

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
)

// missingMGPPointIssues reconciles two representations from the same validated
// converter artifact. An exact warning/error payload in POINT_ISSUE already
// carries provenance and is persisted through the main diagnostic path. Leave
// unknown codes, weaker info, changed payloads and excess repetitions alone.
func missingMGPPointIssues(issues []json.RawMessage, findings []mgpReportFinding) []json.RawMessage {
	if len(issues) == 0 {
		return nil
	}
	var compact bytes.Buffer
	fingerprint := func(raw json.RawMessage) ([sha256.Size]byte, bool) {
		compact.Reset()
		if len(raw) > 65536 || json.Compact(&compact, raw) != nil {
			return [sha256.Size]byte{}, false
		}
		return sha256.Sum256(compact.Bytes()), true
	}
	matches := make(map[[sha256.Size]byte]int)
	for _, finding := range findings {
		if finding.Code != "POINT_ISSUE" || (finding.Severity != "warning" && finding.Severity != "error") {
			continue
		}
		if key, ok := fingerprint(finding.Details); ok {
			matches[key]++
		}
	}
	var missing []json.RawMessage
	for _, issue := range issues {
		key, ok := fingerprint(issue)
		// Invalid/oversized entries are still returned so the established
		// stage validation rejects them, never silently suppresses them.
		if ok && matches[key] > 0 {
			matches[key]--
			continue
		}
		missing = append(missing, issue)
	}
	return missing
}
