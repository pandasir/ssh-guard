package desktopui

import "time"

// Clock readings carry both Go's monotonic time and the wall clock. A sleep
// can advance only the latter. A backward clock must not extend a grant.
type observationTimeline struct {
	approved, start, release, end, next, previous time.Time
	interval, duration                            time.Duration
	pausedUntil                                   time.Time
	number                                        int
	finalRead, http, closing                      bool
}

type observationPoint struct {
	number                       int
	at, until, expires           time.Time
	from                         time.Time // lower HTTP bound, with at as its exclusive upper bound
	final, baseline, interrupted bool
	skip                         string
}

func newObservationTimeline(p observationPlan, now time.Time) observationTimeline {
	s := observationTimeline{approved: now, start: now, next: now, previous: now, interval: p.interval, duration: p.duration, http: p.form.http, finalRead: p.form.http && p.form.finalRead}
	switch {
	case p.wait > 0:
		s.end = now.Add(p.wait)
	case !p.release.IsZero():
		s.release, s.start, s.previous = p.release, p.release, p.release
		s.end = p.release.Add(p.duration)
	default:
		s.release, s.end = now, now.Add(p.duration)
	}
	return s
}

func (s observationTimeline) clock(now time.Time) time.Time {
	elapsed := max(now.Sub(s.approved), now.Round(0).Sub(s.approved.Round(0)))
	return s.approved.Add(elapsed)
}

func (s *observationTimeline) mark(now time.Time) bool {
	now = s.clock(now)
	if !s.release.IsZero() || !now.Before(s.end) || now.Before(s.start) {
		return false
	}
	s.release, s.next, s.end = now, now, now.Add(s.duration)
	return true
}

func (s observationTimeline) deadline() time.Time {
	if s.finalRead && !s.release.IsZero() {
		return s.end.Add(observationTimeout)
	}
	return s.end
}

// Claim each point before dispatch. Missing slots become explicit gaps, not
// queued work. The sole possible read at T+D covers only the preceding tail.
func (s *observationTimeline) take(now time.Time, paused bool) (observationPoint, string) {
	now = s.clock(now)
	if now.Before(s.next) {
		return observationPoint{}, ""
	}
	point := observationPoint{at: s.next, from: s.previous, baseline: s.release.IsZero()}
	point.interrupted = point.from.Before(s.pausedUntil) && !point.at.Before(s.pausedUntil)
	if !point.at.Before(s.end) {
		if s.release.IsZero() {
			return observationPoint{}, "no_release"
		}
		if !s.http || s.closing {
			return observationPoint{}, "completed"
		}
		point.final = true
		point.until = s.end
		point.expires = s.deadline()
		s.closing = true
		if !s.finalRead {
			point.skip = "missing"
		}
	} else {
		point.until = point.at.Add(s.interval)
		if point.until.After(s.end) {
			point.until = s.end
		}
		point.expires = point.until
		s.previous, s.next = point.at, point.until
	}
	s.number++
	point.number = s.number
	if paused || !point.at.After(s.pausedUntil) {
		point.skip = "paused"
	} else if !now.Before(point.expires) || now.Sub(point.at) > time.Second {
		if point.skip == "" {
			point.skip = "missed"
		}
	}
	return point, ""
}

func (pt observationPoint) includes(check string) bool {
	if check == "http" {
		return pt.at.After(pt.from)
	}
	return !pt.final
}
