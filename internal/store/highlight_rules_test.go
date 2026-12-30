package store

import (
	"context"
	"path/filepath"
	"testing"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/termhighlight"
)

func TestHighlightRulesAndTagBindingsCRUD(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "vault.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	vault := setupTestVault(t, s)

	// Host highlight scheme round-trip
	id, err := testCredentialWriter(t, s, vault).CreateHost(&Host{
		Name:            "prod-web",
		Address:         "10.0.0.5",
		Port:            22,
		Username:        "ops",
		AuthType:        AuthPassword,
		HighlightScheme: termhighlight.SchemeLogs,
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	gotHost, err := s.GetHost(id)
	if err != nil || gotHost.HighlightScheme != termhighlight.SchemeLogs {
		t.Fatalf("GetHost highlight_scheme = %q (err=%v), want %q", gotHost.HighlightScheme, err, termhighlight.SchemeLogs)
	}
	gotHost.HighlightScheme = termhighlight.SchemeNetwork
	if err := testCredentialWriter(t, s, vault).UpdateHost(gotHost); err != nil {
		t.Fatalf("UpdateHost: %v", err)
	}
	hosts, err := s.ListHosts()
	if err != nil || len(hosts) != 1 || hosts[0].HighlightScheme != termhighlight.SchemeNetwork {
		t.Fatalf("ListHosts highlight_scheme mismatch: %+v (err=%v)", hosts, err)
	}

	// Tag highlight bindings
	if err := s.SaveHostLabel(TagLabel, 0, "prod"); err != nil {
		t.Fatalf("SaveHostLabel: %v", err)
	}
	tags, err := s.ListHostLabels(TagLabel)
	if err != nil || len(tags) != 1 {
		t.Fatalf("ListHostLabels: %+v (err=%v)", tags, err)
	}
	tag := tags[0]
	if err := s.SetTagHighlightScheme(tag.ID, termhighlight.SchemeLogs); err != nil {
		t.Fatalf("SetTagHighlightScheme: %v", err)
	}
	tagMap, err := s.TagHighlightSchemeMap()
	if err != nil || tagMap["prod"] != termhighlight.SchemeLogs {
		t.Fatalf("TagHighlightSchemeMap = %+v (err=%v)", tagMap, err)
	}
	if err := s.SetTagHighlightScheme(tag.ID, ""); err != nil {
		t.Fatalf("clear SetTagHighlightScheme: %v", err)
	}
	tagMap, err = s.TagHighlightSchemeMap()
	if err != nil || len(tagMap) != 0 {
		t.Fatalf("expected empty tag bindings after clear, got %+v", tagMap)
	}

	// Custom rules CRUD & validation
	if _, err := s.CreateHighlightRule(termhighlight.CustomRule{
		Name: "bad", Pattern: "[unclosed", MatchMode: termhighlight.MatchModeRegex,
		SchemeScope: termhighlight.SchemeAll, ColorSlot: termhighlight.SlotDanger, Enabled: true,
	}); err == nil {
		t.Fatal("expected invalid regex to be rejected")
	}

	r1ID, err := s.CreateHighlightRule(termhighlight.CustomRule{
		Name: "Alert", Pattern: "ALERT", MatchMode: termhighlight.MatchModeLiteral,
		SchemeScope: termhighlight.SchemeAll, ColorSlot: termhighlight.SlotDanger, Bold: true, OverrideFG: true, Priority: 10, Enabled: true,
	})
	if err != nil {
		t.Fatalf("CreateHighlightRule: %v", err)
	}
	r2ID, err := s.CreateHighlightRule(termhighlight.CustomRule{
		Name: "ReqID", Pattern: `REQ-\d+`, MatchMode: termhighlight.MatchModeRegex, IgnoreCase: true,
		SchemeScope: termhighlight.SchemeLogs, ColorSlot: termhighlight.SlotInfo, Priority: 20, Enabled: true,
	})
	if err != nil {
		t.Fatalf("CreateHighlightRule 2: %v", err)
	}

	rules, err := s.ListHighlightRules()
	if err != nil || len(rules) != 2 || rules[0].ID != r2ID || rules[1].ID != r1ID {
		t.Fatalf("unexpected priority-sorted rules: %+v (err=%v)", rules, err)
	}

	rules[0].Enabled = false
	if err := s.UpdateHighlightRule(rules[0]); err != nil {
		t.Fatalf("UpdateHighlightRule: %v", err)
	}
	if err := s.DeleteHighlightRule(r1ID); err != nil {
		t.Fatalf("DeleteHighlightRule: %v", err)
	}
	rules, err = s.ListHighlightRules()
	if err != nil || len(rules) != 1 || rules[0].Enabled {
		t.Fatalf("after update/delete: %+v (err=%v)", rules, err)
	}

	if err := s.ReplaceHighlightRules([]termhighlight.CustomRule{{
		Name: "Imported", Pattern: "FATAL", MatchMode: termhighlight.MatchModeLiteral,
		SchemeScope: termhighlight.SchemeAll, ColorSlot: termhighlight.SlotDanger, Dim: true, Enabled: true,
	}}); err != nil {
		t.Fatalf("ReplaceHighlightRules: %v", err)
	}
	rules, err = s.ListHighlightRules()
	if err != nil || len(rules) != 1 || rules[0].Name != "Imported" || !rules[0].Dim {
		t.Fatalf("after ReplaceHighlightRules: %+v (err=%v)", rules, err)
	}
}

func TestVaultBackupRestoreHighlightState(t *testing.T) {
	dir := t.TempDir()
	src, err := Open(filepath.Join(dir, "src.db"))
	if err != nil {
		t.Fatalf("Open src: %v", err)
	}
	defer src.Close()

	vault := crypto.NewVault()
	defer vault.Lock()
	meta, err := vault.Setup("MasterPass!123")
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if err := src.SaveVaultMeta(meta); err != nil {
		t.Fatalf("SaveVaultMeta: %v", err)
	}

	if err := src.SaveHostLabel(TagLabel, 0, "router"); err != nil {
		t.Fatalf("SaveHostLabel: %v", err)
	}
	tags, err := src.ListHostLabels(TagLabel)
	if err != nil || len(tags) != 1 {
		t.Fatalf("ListHostLabels: %+v (err=%v)", tags, err)
	}
	tag := tags[0]
	if err := src.SetTagHighlightScheme(tag.ID, termhighlight.SchemeNetwork); err != nil {
		t.Fatalf("SetTagHighlightScheme: %v", err)
	}

	sec, err := vault.EncryptSecret([]byte("s3cr3t"))
	if err != nil {
		t.Fatalf("EncryptSecret: %v", err)
	}
	if _, err := testCredentialWriter(t, src, vault).CreateHost(&Host{
		Name:            "edge-01",
		Address:         "10.10.0.1",
		Port:            22,
		Username:        "netops",
		AuthType:        AuthPassword,
		EncSecretDEK:    sec.EncDEK,
		EncSecretData:   sec.EncSecret,
		TagIDs:          []int64{tag.ID},
		HighlightScheme: termhighlight.SchemeLogs,
	}); err != nil {
		t.Fatalf("CreateHost: %v", err)
	}

	if _, err := src.CreateHighlightRule(termhighlight.CustomRule{
		Name: "BGP Down", Pattern: "BGP.*DOWN", MatchMode: termhighlight.MatchModeRegex, IgnoreCase: true,
		SchemeScope: termhighlight.SchemeNetwork, ColorSlot: termhighlight.SlotDanger, Bold: true, Dim: true, OverrideFG: true, Priority: 50, Enabled: true,
	}); err != nil {
		t.Fatalf("CreateHighlightRule: %v", err)
	}

	backupPath := filepath.Join(dir, "vault.sgbak")
	if err := src.ExportVault(context.Background(), vault, "BackupPass!123", backupPath); err != nil {
		t.Fatalf("ExportVault: %v", err)
	}

	dst, err := Open(filepath.Join(dir, "dst.db"))
	if err != nil {
		t.Fatalf("Open dst: %v", err)
	}
	defer dst.Close()

	if err := dst.RestoreVault(context.Background(), backupPath, "BackupPass!123", "NewMaster!456"); err != nil {
		t.Fatalf("RestoreVault: %v", err)
	}

	hosts, err := dst.ListHosts()
	if err != nil || len(hosts) != 1 || hosts[0].HighlightScheme != termhighlight.SchemeLogs {
		t.Fatalf("restored hosts = %+v (err=%v)", hosts, err)
	}
	tagMap, err := dst.TagHighlightSchemeMap()
	if err != nil || tagMap["router"] != termhighlight.SchemeNetwork {
		t.Fatalf("restored tag bindings = %+v (err=%v)", tagMap, err)
	}
	rules, err := dst.ListHighlightRules()
	if err != nil || len(rules) != 1 || rules[0].Name != "BGP Down" || !rules[0].OverrideFG || !rules[0].Dim || rules[0].Priority != 50 {
		t.Fatalf("restored highlight rules = %+v (err=%v)", rules, err)
	}
}
