package historian

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// DefaultRetentionDays is the contract-required default history retention.
const DefaultRetentionDays = 365

// DefaultRetentionMS is the target TTL for root.miniscada.** in milliseconds.
const DefaultRetentionMS = int64(DefaultRetentionDays) * 24 * 60 * 60 * 1000

// miniscadaTTLPath is the fixed tree-model path the retention rule must cover.
const miniscadaTTLPath = "root.miniscada.**"

// TTLRule is one TTL rule reported by SHOW ALL TTL. TTL is the number of
// milliseconds; a value < 0 means the path never expires (INF).
type TTLRule struct {
	Path string `json:"path"`
	TTL  int64  `json:"ttlMs"`
}

// TTLStatus is the read-only retention diagnostic surfaced to administrators.
// It never modifies the database: applying a rule remains an explicit
// scadactl retention action with preview and confirmation.
type TTLStatus struct {
	Status      string    `json:"status"`
	TargetPath  string    `json:"targetPath"`
	TargetFound bool      `json:"targetFound"`
	TargetTTL   int64     `json:"targetTTLms,omitempty"`
	ExpectedTTL int64     `json:"expectedTTLms,omitempty"`
	RuleCount   int       `json:"ruleCount"`
	Rules       []TTLRule `json:"rules,omitempty"`
}

// TTLStatus queries the current TTL rules and reports whether the 365-day
// default for root.miniscada.** is in effect. It is strictly read-only.
func (d *IoTDB) TTLStatus(ctx context.Context) (TTLStatus, error) {
	return d.TTLStatusFor(ctx, DefaultRetentionMS)
}

// TTLStatusFor compares the target rule against an operator-configured retention
// instead of the compiled default, so changing the setting changes the verdict.
func (d *IoTDB) TTLStatusFor(ctx context.Context, expectedMS int64) (TTLStatus, error) {
	if err := d.beginOp(); err != nil {
		return TTLStatus{}, err
	}
	defer d.endOp()
	if err := ctx.Err(); err != nil {
		return TTLStatus{}, err
	}
	session, err := d.pool.GetSession()
	if err != nil {
		return TTLStatus{}, err
	}
	defer d.pool.PutBack(session)
	timeout := int64(5000)
	ds, err := session.ExecuteQueryStatement("SHOW ALL TTL", &timeout)
	if err != nil {
		return TTLStatus{}, err
	}
	defer ds.Close()
	status := TTLStatus{Status: "unconfigured", TargetPath: miniscadaTTLPath}
	for {
		more, err := ds.Next()
		if err != nil {
			return TTLStatus{}, err
		}
		if !more {
			break
		}
		if status.RuleCount > 1000 {
			return TTLStatus{}, errors.New("too many TTL rules")
		}
		p, err := ds.GetString("Device")
		if err != nil {
			return TTLStatus{}, err
		}
		raw, err := ds.GetString("TTL(ms)")
		if err != nil {
			return TTLStatus{}, err
		}
		ttl := parseTTL(raw)
		status.Rules = append(status.Rules, TTLRule{Path: p, TTL: ttl})
		status.RuleCount++
		if p == miniscadaTTLPath {
			status.TargetFound = true
			status.TargetTTL = ttl
		}
	}
	status.ExpectedTTL = expectedMS
	status.Status = classifyTTL(status.TargetFound, status.TargetTTL, expectedMS)
	return status, nil
}

// classifyTTL maps a target-rule observation to a status word. It is pure so
// the decision can be tested without a database.
func classifyTTL(found bool, ttl, expected int64) string {
	if expected <= 0 {
		expected = DefaultRetentionMS
	}
	switch {
	case found && ttl == expected:
		return "matching"
	case found:
		return "custom"
	default:
		return "unconfigured"
	}
}

// parseTTL converts the SHOW ALL TTL TTL(ms) value to milliseconds. IoTDB
// renders an unlimited rule as INF; any value that fails to parse as a finite
// non-negative integer is reported as unlimited (-1).
func parseTTL(raw string) int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return -1
	}
	if strings.EqualFold(trimmed, "INF") {
		return -1
	}
	n, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || n < 0 {
		return -1
	}
	return n
}
