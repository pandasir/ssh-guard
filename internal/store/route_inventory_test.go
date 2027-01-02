package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func TestInventoryRevisionUpgradeAndCrossClientChanges(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "settings.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	legacy := &Store{db: db}
	mustBackupExec(t, legacy, legacySchema)
	for _, migration := range migrations[:22] {
		mustBackupExec(t, legacy, migration)
	}
	mustBackupExec(t, legacy, "PRAGMA user_version = 22")
	vault := setupTestVault(t, legacy)
	settings := AISettings{Policy: "allow", BaseURL: aiTestURL, Model: aiTestModel}
	if err := legacy.SaveAISettings(ctx, vault, settings, []byte(aiTestKey), false); err != nil {
		t.Fatal(err)
	}
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.AISettings(ctx, vault)
	if err != nil || got.Revision != 1 || got.Model != aiTestModel {
		t.Fatal("upgrade lost AI settings", err)
	}
	assertAIKey(t, st, vault, got, aiTestKey)
	revision := func() int64 {
		t.Helper()
		v, err := st.InventoryRevision(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := revision()
	// Writes on an already-open second connection must invalidate old
	// snapshots, even when SQLite's timestamps have not ticked yet.
	for _, edit := range []string{
		"INSERT INTO host_groups (name) VALUES ('prod')",
		"INSERT INTO ssh_keys (name,enc_secret_dek,enc_secret_data) VALUES ('shared','dek','data')",
		"INSERT INTO hosts (name,address,username,auth_type,group_id,ssh_key_id) VALUES ('jump','jump.example','user','private_key',1,1),('target','end.example','user','private_key',1,1)",
		"INSERT INTO host_jumps VALUES (2,0,1)",
		"INSERT INTO known_hosts (host_id,key_type,fingerprint,public_key_b64) VALUES (1,'fixture','pin','public')",
		"UPDATE host_groups SET name='other'",
		"UPDATE ssh_keys SET certificate='certificate'",
		"UPDATE hosts SET username='operator' WHERE id=1",
		"UPDATE known_hosts SET fingerprint='new'",
		"DELETE FROM host_jumps",
		"DELETE FROM known_hosts",
	} {
		mustBackupExec(t, legacy, edit)
		after := revision()
		if after <= before {
			t.Fatalf("missing inventory invalidation after %s", edit)
		}
		before = after
	}
	st.AddAuditLog(1, "jump", "CONNECT", "INFO", "", "")
	mustBackupExec(t, legacy, "BEGIN; UPDATE hosts SET username='temporary'; ROLLBACK")
	if revision() != before {
		t.Fatal("audit or rolled-back update invalidated inventory")
	}
}

func TestRouteInventoryRestrictsAndResolvesDependencies(t *testing.T) {
	st := backupTestStore(t)
	mustBackupExec(t, st, `INSERT INTO host_groups (name) VALUES ('included'),('other');
		INSERT INTO ssh_keys (name,enc_secret_dek,enc_secret_data) VALUES ('shared','dek','data'),('other','x','y');
		INSERT INTO hosts (name,address,username,auth_type,group_id,ssh_key_id) VALUES
		 ('first','first.example','operator','private_key',1,1), ('second','second.example','operator','private_key',1,1),
		 ('end','end.example','operator','private_key',1,1), ('other','other.example','operator','private_key',2,2);
		INSERT INTO host_jumps VALUES (3,0,2),(2,0,1);`)
	inv, err := st.ReadRouteInventory(t.Context(), []int64{2, 3, 3})
	if err != nil || len(inv.hosts) != 3 || len(inv.Groups) != 1 || inv.Groups[1] != "included" || len(inv.Keys) != 1 || inv.Keys[1].Secret.EncDEK != "dek" {
		t.Fatal("incorrect dependency scope", err)
	}
	if _, err := inv.ResolveRoute(4); !errors.Is(err, ErrNotFound) {
		t.Fatal("unselected host resolved", err)
	}
	target, err := st.GetHost(3)
	if err != nil {
		t.Fatal(err)
	}
	want, err := st.ResolveRoute(t.Context(), *target)
	if err != nil {
		t.Fatal(err)
	}
	mustBackupExec(t, st, "INSERT INTO host_jumps VALUES (1,0,3)")
	got, err := inv.ResolveRoute(3)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("snapshot lost original route", err)
	}
	changed, err := st.ReadRouteInventory(t.Context(), []int64{3})
	if err != nil || changed.Revision <= inv.Revision {
		t.Fatal("missing updated route", err)
	}
	if _, err := changed.ResolveRoute(3); err == nil {
		t.Fatal("cyclic route accepted")
	}
}
