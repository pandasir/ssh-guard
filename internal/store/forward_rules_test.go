package store

import (
	"path/filepath"
	"testing"
)

func TestTunnelStartupBoundToDeviceAndJumpRoute(t *testing.T) {
	s, vault, gateway := backupTestSource(t)
	w := testCredentialWriter(t, s, vault)
	target := Host{Name: "target", Address: "target.example", Port: 22, Username: "ops", AuthType: AuthAgent, JumpIDs: []int64{gateway.ID}}
	var err error
	target.ID, err = w.CreateHost(&target)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveForwardRule(ForwardRule{HostID: target.ID, Kind: ForwardDynamic, Listen: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	check := func(st *Store, want bool) ForwardRule {
		t.Helper()
		rules, err := st.ListForwardRules(target.ID)
		if err != nil || len(rules) != 1 || rules[0].AutoStart != want {
			t.Fatalf("want auto_start=%v: %+v %v", want, rules, err)
		}
		return rules[0]
	}
	rule := check(s, false)
	if err := s.SetForwardAutoStart(rule, true); err != nil {
		t.Fatal(err)
	}
	target.Notes = "updated label"
	if err := w.UpdateHost(&target); err != nil {
		t.Fatal(err)
	}
	check(s, true)
	snapshot := filepath.Join(t.TempDir(), "tunnels.sshguard")
	if err := s.ExportVault(t.Context(), vault, backupTestPass, snapshot); err != nil {
		t.Fatal(err)
	}
	restored := backupTestStore(t)
	if err := restored.RestoreVault(t.Context(), snapshot, backupTestPass, backupTestNext); err != nil {
		t.Fatal(err)
	}
	check(restored, false)
	gateway.Address = "new-gateway.example"
	if err := w.UpdateHost(&gateway); err != nil {
		t.Fatal(err)
	}
	check(s, false)
	if err := s.SetForwardAutoStart(rule, true); err != nil {
		t.Fatal(err)
	}
	target.JumpIDs = nil
	if err := w.UpdateHost(&target); err != nil {
		t.Fatal(err)
	}
	check(s, false)
}
