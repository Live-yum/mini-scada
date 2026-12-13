// Package alarm implements read-only threshold evaluation and its internal
// persistence. Rule evaluation does not depend on storage, acknowledgement or
// transport; neither the evaluator nor the store controls industrial devices.
package alarm

import (
	"errors"
	"math"
	"time"
)

// Comparator specifies how the threshold or boolean condition is entered.
type Comparator string

const (
	High          Comparator = "high"
	Low           Comparator = "low"
	Boolean       Comparator = "boolean"
	Stale         Comparator = "stale"
	MQTTLink      Comparator = "mqtt_link"
	ModbusTCPLink Comparator = "modbus_tcp_link"
	OPCUALink     Comparator = "opcua_link"
)

type Config struct {
	Comparator Comparator
	Threshold  float64
	Deadband   float64
	Target     bool
	Duration   time.Duration // minimum uninterrupted duration; zero means immediate
	MaxGap     time.Duration // longest acceptable interval for a delayed rule
}

type Rule struct {
	config Config
	valid  bool
}

func NewRule(config Config) (Rule, error) {
	if config.Duration < 0 || config.MaxGap < 0 || (config.Duration > 0 && config.MaxGap == 0) {
		return Rule{}, errors.New("invalid alarm duration or observation gap")
	}
	switch config.Comparator {
	case High, Low:
		if !finite(config.Threshold) || !finite(config.Deadband) || config.Deadband < 0 ||
			(config.Comparator == High && !finite(config.Threshold-config.Deadband)) ||
			(config.Comparator == Low && !finite(config.Threshold+config.Deadband)) {
			return Rule{}, errors.New("invalid threshold or deadband")
		}
	case Stale, MQTTLink, ModbusTCPLink, OPCUALink:
		if config.Duration != 0 || config.MaxGap != 0 || config.Threshold != 0 || config.Deadband != 0 || config.Target {
			return Rule{}, errors.New("health alarms use the collector verdict")
		}
	case Boolean:
		if config.Threshold != 0 || config.Deadband != 0 {
			return Rule{}, errors.New("boolean alarm cannot have a numeric threshold or deadband")
		}
	default:
		return Rule{}, errors.New("unknown alarm comparator")
	}
	return Rule{config: config, valid: true}, nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

type Sample struct {
	At               time.Time
	Quality          string // only the collector's explicit "good" is used for value alarms
	Number           *float64
	Boolean          *bool
	FreshnessExpired bool
	EndpointUp       *bool
}

type Phase string

const (
	Normal  Phase = "normal"
	Pending Phase = "pending"
	Active  Phase = "active"
)

type State struct {
	Phase        Phase
	Since        time.Time // pending start, activation time, or last return to normal
	LastObserved time.Time
}

type Change string

const (
	NoChange  Change = ""
	Activated Change = "activated"
	Recovered Change = "recovered"
)

// Step consumes one observed sample against the previous state. Sample times
// must be monotonic: replays/duplicates cannot advance the delay or roll back a
// state. Bad or mistyped data breaks a pending interval but never fabricates a
// recovery for an active alarm. Communication/staleness policy is separate.
func (rule Rule) Step(old State, s Sample) (State, Change) {
	if !rule.valid || s.At.IsZero() || !s.At.After(old.LastObserved) {
		return old, NoChange
	}
	conf := rule.config
	next := old
	next.LastObserved = s.At
	if next.Phase == "" {
		next.Phase = Normal
	}
	if next.Phase == Pending && conf.MaxGap > 0 && !old.LastObserved.IsZero() && s.At.Sub(old.LastObserved) > conf.MaxGap {
		next.Phase = Normal
		next.Since = time.Time{}
	}
	trigger, recovery, valid := rule.condition(s)
	if !valid {
		if next.Phase == Pending {
			next.Phase = Normal
			next.Since = time.Time{}
		}
		return next, NoChange
	}
	if next.Phase == Active {
		if recovery {
			next.Phase = Normal
			next.Since = s.At
			return next, Recovered
		}
		return next, NoChange
	}
	if !trigger {
		if next.Phase == Pending {
			next.Phase = Normal
			next.Since = time.Time{}
		}
		return next, NoChange
	}
	if next.Phase != Pending {
		next.Phase = Pending
		next.Since = s.At
	}
	if s.At.Sub(next.Since) >= conf.Duration {
		next.Phase = Active
		next.Since = s.At
		return next, Activated
	}
	return next, NoChange
}

func (rule Rule) condition(s Sample) (trigger, recovery, valid bool) {
	conf := rule.config
	if conf.Comparator.EndpointProtocol() != "" {
		if s.EndpointUp == nil {
			return false, false, false
		}
		return !*s.EndpointUp, *s.EndpointUp, true
	}
	if conf.Comparator == Stale {
		if s.FreshnessExpired && s.Quality == "stale" {
			return true, false, true
		}
		// Only a new Good sample proves acquisition has recovered. Bad, driver
		// stale, system start and operator stop do not clear a persisted alarm.
		if !s.FreshnessExpired && s.Quality == "good" {
			return false, true, true
		}
		return false, false, false
	}
	if s.Quality != "good" {
		return false, false, false
	}
	if conf.Comparator == Boolean {
		if s.Boolean == nil || s.Number != nil {
			return false, false, false
		}
		return *s.Boolean == conf.Target, *s.Boolean != conf.Target, true
	}
	if s.Number == nil || s.Boolean != nil || !finite(*s.Number) {
		return false, false, false
	}
	v := *s.Number
	if conf.Comparator == High {
		return v >= conf.Threshold, v < conf.Threshold-conf.Deadband, true
	}
	return v <= conf.Threshold, v > conf.Threshold+conf.Deadband, true
}
