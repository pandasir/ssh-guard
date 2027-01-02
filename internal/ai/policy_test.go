package ai

import (
	"testing"

	"ssh-guard/internal/store"
)

func TestPolicyUsesEverySource(t *testing.T) {
	groups := []store.HostLabel{{ID: 1, Name: "prod"}, {ID: 2, Name: "Prod/data"}, {ID: 3, Name: "production"}}
	settings := store.AISettings{Policy: Allow, Groups: map[int64]string{1: LocalOnly, 2: Allow}, Hosts: map[int64]string{5: Allow, 6: Disabled}}
	prod := store.Host{ID: 5, GroupID: 2}
	moved := store.Host{ID: 5, GroupID: 3}
	blocked := store.Host{ID: 6}
	temporary := store.Host{}
	for _, tc := range []struct {
		name  string
		route []store.Host
		local bool
		want  string
	}{
		{"child cannot widen parent", []store.Host{prod}, false, LocalOnly},
		{"moved to similarly named sibling", []store.Host{moved}, false, Allow},
		{"jump restricts target", []store.Host{prod, moved}, false, LocalOnly},
		{"disabled jump", []store.Host{blocked, prod}, false, Disabled},
		{"unknown group", []store.Host{{ID: 9, GroupID: 999}}, false, Disabled},
		{"missing saved source", nil, false, Disabled},
		{"temporary", []store.Host{temporary}, false, LocalOnly},
		{"temporary via disabled jump", []store.Host{blocked, temporary}, false, Disabled},
		{"local terminal", nil, true, Allow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := EffectivePolicy(settings, tc.local, tc.route, groups); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	settings.Policy = Disabled
	if EffectivePolicy(settings, true, nil, nil) != Disabled || EffectivePolicy(settings, false, []store.Host{moved}, groups) != Disabled {
		t.Fatal("global restriction was lost")
	}
}

func TestPolicyFoldsGroupPathsBeforeMatchingAncestors(t *testing.T) {
	groups := []store.HostLabel{
		{ID: 1, Name: "K"},
		{ID: 2, Name: "k"},
		{ID: 3, Name: "k/生产"},
		{ID: 4, Name: "K/生产/Web/Api"},
		{ID: 5, Name: "kafka/生产"},
		{ID: 6, Name: "Ops/K"},
		{ID: 7, Name: "ops/K/生产/数据库"},
		{ID: 8, Name: "OPS/Key/生产"},
	}
	settings := store.AISettings{Policy: Allow, Groups: map[int64]string{
		1: Disabled, 2: Allow, 3: Allow, 6: LocalOnly, 7: Allow,
	}}
	for _, tc := range []struct {
		name    string
		groupID int64
		want    string
	}{
		{"equivalent groups use strictest policy", 2, Disabled},
		{"wide parent spelling", 3, Disabled},
		{"root policy reaches nested group", 4, Disabled},
		{"root prefix is not an ancestor", 5, Allow},
		{"mixed case and wide child spelling", 7, LocalOnly},
		{"nested prefix is not an ancestor", 8, Allow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := []store.Host{{ID: 1, GroupID: tc.groupID}}
			if got := EffectivePolicy(settings, false, route, groups); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
