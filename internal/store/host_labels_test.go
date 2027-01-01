package store

import (
	"errors"
	"slices"
	"testing"
)

func TestHostGroupMoveAndLabelBatchAreAtomic(t *testing.T) {
	s, v, h := backupTestSource(t)
	w := testCredentialWriter(t, s, v)
	for _, path := range []string{"生产_%/华东/服务", "生产_A/华南"} {
		if err := s.SaveHostLabel(GroupLabel, 0, path); err != nil {
			t.Fatal(err)
		}
	}
	groups, err := s.ListHostLabels(GroupLabel)
	if err != nil || len(groups) != 5 {
		t.Fatalf("groups %+v: %v", groups, err)
	}
	ids := make(map[string]int64)
	for _, g := range groups {
		ids[g.Name] = g.ID
	}
	root := ids["生产_%"]
	if err := s.DeleteHostLabel(GroupLabel, root); !errors.Is(err, ErrGroupHasChildren) {
		t.Fatalf("removed parent: %v", err)
	}
	if err := s.SaveHostLabel(GroupLabel, root, "生产_%/华东/recursive"); err == nil {
		t.Fatal("moved into child")
	}
	if err := s.SaveHostLabel(GroupLabel, root, "中心/线上"); err != nil {
		t.Fatal(err)
	}
	groups, err = s.ListHostLabels(GroupLabel)
	if err != nil || !slices.Contains(groups, HostLabel{ID: ids["生产_%/华东/服务"], Name: "中心/线上/华东/服务"}) || !slices.Contains(groups, HostLabel{ID: ids["生产_A/华南"], Name: "生产_A/华南"}) {
		t.Fatalf("move changed unrelated names or IDs: %+v %v", groups, err)
	}
	for _, name := range []string{"api", "db"} {
		if err := s.SaveHostLabel(TagLabel, 0, name); err != nil {
			t.Fatal(err)
		}
	}
	tags, err := s.ListHostLabels(TagLabel)
	if err != nil || len(tags) != 2 {
		t.Fatal(err)
	}
	change := HostLabelChange{GroupID: &root, AddTags: []int64{tags[0].ID, tags[1].ID}}
	if err := w.UpdateHostLabels(t.Context(), []int64{h.ID, 999}, change); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing selection: %v", err)
	}
	if saved, err := s.GetHost(h.ID); err != nil || saved.GroupID != 0 || len(saved.TagIDs) != 0 {
		t.Fatalf("partial batch %#v %v", saved, err)
	}
	for range 2 {
		if err := w.UpdateHostLabels(t.Context(), []int64{h.ID}, change); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.UpdateHostLabels(t.Context(), []int64{h.ID}, HostLabelChange{RemoveTags: []int64{tags[1].ID}}); err != nil {
		t.Fatal(err)
	}
	saved, err := s.GetHost(h.ID)
	if err != nil || saved.GroupID != root || !slices.Equal(saved.TagIDs, []int64{tags[0].ID}) || saved.EncSecretData != h.EncSecretData {
		t.Fatalf("unexpected update: %+v %v", saved, err)
	}
}

func TestClientImportGroupRollback(t *testing.T) {
	s, v, _ := backupTestSource(t)
	w := testCredentialWriter(t, s, v)
	batch := []ImportHost{
		{GroupPath: "Ops/East", Host: Host{Name: "a", Address: "a.example", Port: 22, Username: "ops", AuthType: AuthPending}},
		{GroupPath: "Ops//West", Host: Host{Name: "b", Address: "b.example", Port: 22, Username: "ops", AuthType: AuthPending}},
	}
	if err := w.ImportHosts(t.Context(), batch); err == nil {
		t.Fatal("accepted invalid group path")
	}
	if groups, err := s.ListHostLabels(GroupLabel); err != nil || len(groups) > 0 {
		t.Fatalf("leaked groups after rollback: %+v %v", groups, err)
	}
	batch[1].GroupPath = "ops/West"
	if err := w.ImportHosts(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	if groups, err := s.ListHostLabels(GroupLabel); err != nil || len(groups) != 3 || groups[2].Name != "Ops/West" {
		t.Fatalf("did not reuse parent: %+v %v", groups, err)
	}
}
