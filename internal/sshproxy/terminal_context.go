package sshproxy

import "ssh-guard/internal/store"

// TerminalContextReady excludes authentication output and incomplete PTY jumps.
func (s *LiveSession) TerminalContextReady() bool {
	if s == nil || !s.guardActive.Load() || s.ptyJumpMode && (!s.ptyTargetReady.Load() || s.ptyManualTakeover.Load()) {
		return false
	}
	select {
	case <-s.done:
		return false
	case <-s.transportDone:
		return false
	default:
		return true
	}
}

// MatchesTerminalRoute checks the live endpoints as well as the saved route.
// In PTY mode the last SSH transport ends at the bastion, one hop earlier.
func (s *LiveSession) MatchesTerminalRoute(route []store.Host) bool {
	if !s.TerminalContextReady() || len(route) == 0 || s.host == nil || !s.host.SameSSHRoute(route[len(route)-1]) {
		return false
	}
	if s.ptyJumpMode {
		route = route[:len(route)-1]
	}
	if len(route) != len(s.routeHosts) {
		return false
	}
	for i, h := range route {
		ep := s.routeHosts[i]
		if ep.ID != h.ID || ep.Address != h.Address || ep.Port != h.Port {
			return false
		}
	}
	return true
}
