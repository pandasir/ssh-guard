package desktopui

import (
	"testing"
	"time"
)

func TestObservationAuthorizedTimeline(t *testing.T) {
	a := &App{}
	at := time.Unix(1800000000, 0)
	f := defaultObservationForm("发布后观察二十分钟，关注错误率、服务状态和内存")
	f.scope.Service, f.scope.Route = "orders", "/api/orders"
	p, err := a.compileObservation(f, 1, time.Time{}, at)
	if err != "" || p.duration != 20*time.Minute || p.interval != 30*time.Second || p.wait != 5*time.Minute || p.count != 150 || p.bytes != 8<<20 {
		t.Fatal(p, err)
	}
	for _, bad := range []struct{ minutes, seconds string }{{"0", "30"}, {"31", "30"}, {"1", "9"}, {"1", "90"}, {"1", "x"}} {
		changed := f
		changed.minutes, changed.seconds = bad.minutes, bad.seconds
		if _, err := a.compileObservation(changed, 1, time.Time{}, at); err == "" {
			t.Errorf("accepted invalid window %+v", bad)
		}
	}
	s := newObservationTimeline(*p, at)
	if point, _ := s.take(at, false); point.number != 1 || !point.baseline || point.includes("http") || !point.includes("resources") {
		t.Fatal(point)
	}
	if point, _ := s.take(at, false); point.number != 0 {
		t.Fatal("double start")
	}
	if point, _ := s.take(at.Add(30*time.Second), false); !point.includes("http") || !point.from.Equal(at) || point.skip != "" {
		t.Fatal(point)
	}
	release := at.Add(40 * time.Second)
	if !s.mark(release) || s.mark(release) {
		t.Fatal("release not bound once")
	}
	if point, _ := s.take(release, false); point.number != 3 || !point.at.Equal(release) || !point.from.Equal(at.Add(30*time.Second)) || point.baseline {
		t.Fatal("incorrect last baseline interval", point)
	}
	if point, _ := s.take(release.Add(30*time.Second), true); point.skip != "paused" {
		t.Fatal("paused slot dispatched")
	}
	wake := release.Add(135 * time.Second)
	for range 3 {
		if point, _ := s.take(wake, false); point.skip != "missed" {
			t.Fatal("sleep replay", point)
		}
	}
	if point, _ := s.take(wake, false); point.number != 0 {
		t.Fatal("unplanned sample", point)
	}
	if point, _ := s.take(at, false); point.number != 0 {
		t.Fatal("clock rollback replayed sample")
	}
	for next := release.Add(150 * time.Second); next.Before(s.end); next = next.Add(p.interval) {
		if point, _ := s.take(next, false); point.skip != "" || point.final || !point.at.Equal(next) {
			t.Fatal("skipped valid slot", point)
		}
	}
	last, reason := s.take(s.end, false)
	if reason != "" || !last.final || !last.includes("http") || last.includes("resources") || last.at != s.end || last.expires.Sub(s.end) != 10*time.Second || !last.from.Equal(s.end.Add(-p.interval)) {
		t.Fatal("wrong tail window", last)
	}
	if _, reason = s.take(s.end, false); reason != "completed" {
		t.Fatal("repeated tail read")
	}
	wait := newObservationTimeline(*p, at)
	if wait.mark(wait.end) {
		t.Fatal("late mark")
	}
	for range 10 {
		wait.take(wait.end, false)
	}
	if _, reason := wait.take(wait.end, false); reason != "no_release" {
		t.Fatal("waiting did not expire", reason)
	}
}

func TestObservationNoUnapprovedTailOrHistoricalReplay(t *testing.T) {
	a := &App{}
	now := time.Now()
	f := defaultObservationForm("monitor HTTP for 1 minute")
	f.scope.Service, f.scope.Route = "orders", "/orders"
	f.finalRead = false
	for _, start := range []time.Time{{}, now.Add(-22 * time.Second)} {
		plan, err := a.compileObservation(f, 2, start, now)
		if err != "" {
			t.Fatal(err)
		}
		s := newObservationTimeline(*plan, now)
		initial, _ := s.take(now, false)
		if initial.includes("http") == start.IsZero() || !initial.at.Equal(now) {
			t.Fatal("historical work replayed")
		}
		s.take(now.Add(30*time.Second), false)
		tail, _ := s.take(s.end, false)
		if !tail.final || tail.skip != "missing" {
			t.Fatal("unapproved tail", tail)
		}
		if _, reason := s.take(s.end, false); reason != "completed" {
			t.Fatal(reason)
		}
	}
	if _, err := a.compileObservation(f, 1, now.Add(-time.Minute), now); err == "" {
		t.Fatal("expired change allowed")
	}
	plan, _ := a.compileObservation(f, 1, time.Time{}, now)
	s := newObservationTimeline(*plan, now)
	s.take(now, false)
	s.pausedUntil = now.Add(20 * time.Second)
	point, _ := s.take(now.Add(30*time.Second), false)
	if !point.interrupted || point.skip != "" {
		t.Fatal("pause inside an HTTP window must only exclude the crossed interval")
	}
}
