package ai

import "ssh-guard/internal/store"

const (
	Disabled  = "disabled"
	LocalOnly = "local-only"
	Allow     = "allow"
)

// EffectivePolicy evaluates the current saved route, including the destination.
// A missing SSH route is never interchangeable with a local terminal.
func EffectivePolicy(settings store.AISettings, localTerminal bool, route []store.Host, groups []store.HostLabel) string {
	policy := settings.Policy
	if policy != Allow && policy != LocalOnly {
		return Disabled
	}
	if localTerminal {
		return policy
	}
	if len(route) == 0 {
		return Disabled
	}
	// Fold both paths before GroupContains checks the slash at the parent's
	// byte offset. Equivalent spellings such as K and k differ in UTF-8 length.
	groupPaths := make(map[int64]string, len(groups))
	for _, g := range groups {
		groupPaths[g.ID] = store.AIGroupKey(g.Name)
	}
	for i, host := range route {
		if host.ID <= 0 {
			if i != len(route)-1 || host.ID != 0 {
				return Disabled
			}
			policy = restrict(policy, LocalOnly)
		}
		policy = restrict(policy, settings.Hosts[host.ID])
		if host.GroupID == 0 {
			continue
		}
		group := groupPaths[host.GroupID]
		if group == "" {
			return Disabled
		}
		for id, limit := range settings.Groups {
			if store.GroupContains(groupPaths[id], group) {
				policy = restrict(policy, limit)
			}
		}
	}
	return policy
}

func restrict(current, limit string) string {
	switch limit {
	case "", Allow:
		return current
	case LocalOnly:
		if current != Disabled {
			return LocalOnly
		}
	}
	return Disabled
}
