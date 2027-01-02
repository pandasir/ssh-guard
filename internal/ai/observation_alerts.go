package ai

import (
	"slices"
	"time"
)

// One coordinator owns one alert tracker per immutable task revision.
type ObservationAlerts struct {
	states map[alertKey]*alertState
	events []ObservationEvent
	seen   map[string]bool
}

type alertKey struct{ host, metric string }

type alertState struct {
	last               time.Time
	lastOffset         int64
	source, definition string
	streak, recovering int
	firstID            string
	started            time.Time
	active             int // one-based index into events, stable when the slice grows
}

// Break discards consecutive counts across a pause. An open incident still
// requires a full recovery sequence before a new notification can fire.
func (a *ObservationAlerts) Break() {
	for _, s := range a.states {
		s.streak, s.recovering = 0, 0
	}
}

func (a *ObservationAlerts) Events() []ObservationEvent { return slices.Clone(a.events) }

// Add returns only newly triggered events. Events returns the complete current
// history, including the most recent evidence for each ongoing episode.
func (a *ObservationAlerts) Add(sample ObservationSample, rules ObservationRules) []ObservationEvent {
	if !fleetHost.MatchString(sample.Host) || !fleetEvidence.MatchString(sample.ID) || a.seen[sample.ID] {
		return nil
	}
	if a.states == nil {
		a.states = make(map[alertKey]*alertState)
		a.seen = make(map[string]bool)
	}
	a.seen[sample.ID] = true
	var emitted []ObservationEvent
	for _, metric := range observationMetrics(sample.Check) {
		switch metric {
		case "cpu_percent", "memory_percent", "service_active", "http":
		default:
			continue
		}
		key := alertKey{sample.Host, metric}
		state := a.states[key]
		if state == nil {
			state = &alertState{}
			a.states[key] = state
		}
		if !state.contiguous(sample, rules.Interval) {
			continue
		}
		bad, valid := alertLevel(sample, metric, rules)
		if !valid {
			state.streak, state.recovering = 0, 0
			continue
		}
		if state.active != 0 {
			event := &a.events[state.active-1]
			event.LastID = sample.ID
			event.Ended = sample.End
			if bad {
				state.recovering = 0
			} else {
				state.recovering++
			}
			if state.recovering >= max(1, rules.Recovery) {
				event.Active = false
				state.active = 0
				state.streak, state.recovering = 0, 0
			}
			continue
		}
		if !bad {
			state.streak = 0
			continue
		}
		if state.streak == 0 {
			state.firstID = sample.ID
			state.started = sample.firstErrorAt()
		}
		state.streak++
		if state.streak >= max(1, rules.Consecutive) {
			event := ObservationEvent{Host: sample.Host, Metric: metric, FirstID: state.firstID, LastID: sample.ID, Started: state.started, Ended: sample.End, Active: true}
			a.events = append(a.events, event)
			state.active = len(a.events)
			emitted = append(emitted, event)
		}
	}
	return emitted
}

// Out-of-order delivery cannot extend, clear or duplicate an existing event.
func (s *alertState) contiguous(sample ObservationSample, interval time.Duration) bool {
	if !sample.End.After(sample.Start) || sample.Start.IsZero() {
		s.streak, s.recovering = 0, 0
		return false
	}
	if sample.Start.Before(s.last) {
		return false
	}
	if !sample.Start.Equal(s.last) || interval > 0 && sample.End.Sub(sample.Start) > interval || s.definition != sample.Definition || s.source != sample.Source {
		s.streak, s.recovering = 0, 0
		s.lastOffset = 0
	}
	s.last = sample.End
	s.source, s.definition = sample.Source, sample.Definition
	if sample.Status != "success" {
		s.lastOffset = 0
	}
	if sample.Check == "http" && sample.EndOffset > 0 {
		if sample.Offset < s.lastOffset {
			s.streak, s.recovering = 0, 0
			return false
		}
		s.lastOffset = sample.EndOffset
	}
	return true
}

func alertLevel(s ObservationSample, metric string, r ObservationRules) (bad, valid bool) {
	if s.issue(metric) != "" {
		return false, false
	}
	value := s.Facts[metric]
	switch metric {
	case "service_active":
		return value == 0, true
	case "cpu_percent":
		return value >= int64(r.CPU), r.CPU > 0
	case "memory_percent":
		return value >= int64(r.Memory), r.Memory > 0
	case "http":
		requests := s.Facts["requests"]
		if requests < int64(max(1, r.MinRequests)) || r.ErrorPercent < 1 || r.ErrorPercent > 100 {
			return false, false
		}
		return 100*s.Facts["http_5xx"] >= int64(r.ErrorPercent)*requests, true
	}
	return false, false
}
