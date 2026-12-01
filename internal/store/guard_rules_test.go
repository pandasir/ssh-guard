package store

import (
	"context"
	"strings"
	"testing"
)

func TestGuardRulesValidateEncryptAndManageExceptions(t *testing.T) {
	s, vault, host := backupTestSource(t)
	ctx := context.Background()
	if err := s.SaveGuardRule(ctx, vault, GuardRule{Name: "bad", Action: "block", Pattern: "["}); err == nil {
		t.Fatal("invalid regex accepted")
	}
	if err := s.SaveGuardRule(ctx, vault, GuardRule{Name: "rule", Action: "confirm", Pattern: "secret-pattern"}); err != nil {
		t.Fatal(err)
	}
	var data string
	if err := s.db.QueryRow(`SELECT enc_pattern_data FROM guard_rules`).Scan(&data); err != nil {
		t.Fatal(err)
	}
	if data == "secret-pattern" {
		t.Fatal("pattern stored in plaintext")
	}
	rules, err := s.ListGuardRules(ctx, vault)
	if err != nil || len(rules) != 1 || rules[0].Pattern != "secret-pattern" {
		t.Fatalf("list rules: %+v %v", rules, err)
	}
	rule := rules[0]
	rule.Pattern = "new.*"
	if err := s.SaveGuardRule(ctx, vault, rule); err != nil {
		t.Fatal(err)
	}
	if err := s.SetGuardException(ctx, vault, host.ID, "custom:1", true); err != nil {
		t.Fatal(err)
	}
	exempt, err := s.GuardExceptions(ctx, host.ID)
	if err != nil || !exempt["custom:1"] {
		t.Fatalf("exception: %+v %v", exempt, err)
	}
	if err := s.SetGuardBuiltinAction(ctx, vault, "power", "confirm"); err != nil {
		t.Fatal(err)
	}
	actions, err := s.GuardBuiltinActions(ctx)
	if err != nil || actions["power"] != "confirm" {
		t.Fatalf("builtin action: %+v %v", actions, err)
	}
	if err := s.DeleteGuardRule(ctx, vault, rule.ID); err != nil {
		t.Fatal(err)
	}
	exempt, err = s.GuardExceptions(ctx, host.ID)
	if err != nil || exempt["custom:1"] {
		t.Fatalf("deleted rule exception retained: %+v %v", exempt, err)
	}
}

func TestGuardRulesEnforcePatternAndCountLimits(t *testing.T) {
	s, vault, _ := backupTestSource(t)
	ctx := context.Background()
	if err := s.SaveGuardRule(ctx, vault, GuardRule{Name: "too long", Action: "block", Pattern: strings.Repeat("x", MaxGuardPatternBytes+1)}); err == nil {
		t.Fatal("oversized regex accepted")
	}
	for i := 0; i < MaxGuardRules; i++ {
		if _, err := s.db.Exec(`INSERT INTO guard_rules(name,action,enc_pattern_dek,enc_pattern_data) VALUES ('fixture','block','x','y')`); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveGuardRule(ctx, vault, GuardRule{Name: "extra", Action: "block", Pattern: "x"}); err == nil {
		t.Fatal("rule count limit not enforced")
	}
}
