package mqtt

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Candidate is one JSON field path observed in a previewed message, with the
// scalar type inferred from the value. Paths use dots; arrays are reported as a
// whole and not expanded, so a preview never produces an unbounded path list.
type Candidate struct {
	Path string `json:"path"`
	Type string `json:"type"`
}

// PreviewSample is one bounded observed message. Payload is a truncated,
// valid-UTF-8 preview for display only; the full bytes are never returned.
type PreviewSample struct {
	Topic      string      `json:"topic"`
	QoS        byte        `json:"qos"`
	Retained   bool        `json:"retained"`
	Payload    string      `json:"payload"`
	Truncated  bool        `json:"truncated"`
	Candidates []Candidate `json:"candidates"`
}

const (
	// MaxPreviewMessages bounds how many messages one preview may return.
	MaxPreviewMessages = 50
	// MaxPreviewWindow bounds how long a preview stays subscribed.
	MaxPreviewWindow = 15 * time.Second
	// previewPayloadLimit bounds the returned payload preview bytes.
	previewPayloadLimit = 512
	// maxCandidatePaths bounds the candidate list per message.
	maxCandidatePaths = 256
	// maxCandidateDepth bounds nested object expansion.
	maxCandidateDepth = 4
)

// Preview subscribes for a bounded window and returns up to maxMessages real
// messages with their candidate JSON fields. It performs no write and creates
// no points. The caller supplies credentials only for TLS connections.
func Preview(ctx context.Context, o Options, credentials *Credentials, topics []string, maxMessages int, window time.Duration) ([]PreviewSample, error) {
	if e := ValidateOptions(o); e != nil {
		return nil, e
	}
	if e := validateCredentials(o, credentials); e != nil {
		return nil, e
	}
	if len(topics) == 0 || len(topics) > 100 {
		return nil, errors.New("preview requires 1..100 topics")
	}
	for _, t := range topics {
		if e := ValidateSource(Source{Topic: t}); e != nil {
			return nil, e
		}
	}
	if maxMessages < 1 || maxMessages > MaxPreviewMessages {
		return nil, errors.New("invalid preview message count")
	}
	if window <= 0 || window > MaxPreviewWindow {
		return nil, errors.New("invalid preview window")
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	windowCtx, windowCancel := context.WithTimeout(runCtx, window)
	defer windowCancel()

	collected := make(chan PreviewSample, maxMessages)
	seen := map[string]bool{}
	errCh := make(chan error, 1)
	go func() {
		err := SubscribeMessagesWithCredentials(runCtx, o, credentials, topics, func(m Message) {
			// One sample per distinct topic keeps the result readable and
			// prevents a high-rate topic from filling the whole budget.
			if seen[m.Topic] {
				return
			}
			seen[m.Topic] = true
			select {
			case collected <- buildPreviewSample(m):
			case <-windowCtx.Done():
			}
		}, func(error) {})
		errCh <- err
	}()

	out := make([]PreviewSample, 0, maxMessages)
	for len(out) < maxMessages {
		select {
		case sample := <-collected:
			out = append(out, sample)
		case <-windowCtx.Done():
			// Window elapsed; stop subscribing and return what was observed.
			cancel()
			<-errCh
			sort.Slice(out, func(i, j int) bool { return out[i].Topic < out[j].Topic })
			return out, nil
		case <-ctx.Done():
			cancel()
			<-errCh
			return out, ctx.Err()
		}
	}
	cancel()
	<-errCh
	sort.Slice(out, func(i, j int) bool { return out[i].Topic < out[j].Topic })
	return out, nil
}

// buildPreviewSample copies at most previewPayloadLimit bytes of a valid UTF-8
// payload prefix and extracts candidate field paths from JSON payloads.
func buildPreviewSample(m Message) PreviewSample {
	payload := m.Payload
	truncated := false
	if len(payload) > previewPayloadLimit {
		payload = payload[:previewPayloadLimit]
		truncated = true
	}
	// Trim to a UTF-8 boundary so the preview is always valid text.
	for len(payload) > 0 && !utf8.Valid(payload) {
		payload = payload[:len(payload)-1]
	}
	sample := PreviewSample{
		Topic:      m.Topic,
		QoS:        m.QoS,
		Retained:   m.Retained,
		Payload:    string(payload),
		Truncated:  truncated,
		Candidates: extractCandidates(m.Payload),
	}
	return sample
}

// extractCandidates parses a JSON object and lists its scalar field paths. A
// non-JSON payload yields no candidates: the caller can still configure a raw
// text point from the payload preview.
func extractCandidates(payload []byte) []Candidate {
	if len(payload) == 0 || len(payload) > 1<<20 || !utf8.Valid(payload) {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(payload)))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil
	}
	var out []Candidate
	walkCandidates("", v, 0, &out)
	return out
}

func walkCandidates(prefix string, v any, depth int, out *[]Candidate) {
	if len(*out) >= maxCandidatePaths {
		return
	}
	switch x := v.(type) {
	case map[string]any:
		if depth >= maxCandidateDepth {
			addCandidate(prefix, "object", out)
			return
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			path := k
			if prefix != "" {
				path = prefix + "." + k
			}
			walkCandidates(path, x[k], depth+1, out)
		}
	case []any:
		addCandidate(prefix, "array", out)
	case json.Number:
		if strings.ContainsAny(string(x), ".eE") {
			addCandidate(prefix, "float64", out)
			return
		}
		addCandidate(prefix, "int64", out)
	case string:
		addCandidate(prefix, "text", out)
	case bool:
		addCandidate(prefix, "bool", out)
	case nil:
		addCandidate(prefix, "null", out)
	}
}

func addCandidate(path, typ string, out *[]Candidate) {
	if path == "" || len(*out) >= maxCandidatePaths {
		return
	}
	*out = append(*out, Candidate{Path: path, Type: typ})
}
