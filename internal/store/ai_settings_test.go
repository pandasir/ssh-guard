package store

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"ssh-guard/internal/crypto"
)

const (
	aiTestURL   = "https://private-provider.example/v1"
	aiTestModel = "private-model-marker"
	aiTestKey   = "private-key-marker"
)

func assertAIDefaults(t *testing.T, st *Store, vault *crypto.Vault) {
	t.Helper()
	cfg, err := st.AISettings(t.Context(), vault)
	if err != nil || cfg.Revision != 0 || cfg.Policy != "disabled" || cfg.BaseURL != "" || cfg.Model != "" || cfg.HasKey ||
		cfg.Hosts == nil || cfg.Groups == nil || len(cfg.Hosts) != 0 || len(cfg.Groups) != 0 {
		t.Fatal("expected disabled, empty settings", err)
	}
}

func assertAIKey(t *testing.T, st *Store, vault *crypto.Vault, settings AISettings, want string) {
	t.Helper()
	key, err := st.AIKey(t.Context(), vault, settings)
	defer crypto.Zeroize(key)
	if err != nil || !bytes.Equal(key, []byte(want)) || settings.HasKey != (want != "") {
		t.Fatal("unexpected API key result", err)
	}
}

func TestAISettingsBindingAndPolicies(t *testing.T) {
	ctx := t.Context()
	st, vault, host := backupTestSource(t)
	assertAIDefaults(t, st, vault)
	mustBackupExec(t, st, "INSERT INTO host_groups (id,name) VALUES (1,'old')")
	cfg := AISettings{Policy: "allow", BaseURL: aiTestURL, Model: aiTestModel,
		Hosts: map[int64]string{host.ID: "disabled"}, Groups: map[int64]string{1: "local-only"}}
	if err := st.SaveAISettings(ctx, vault, cfg, []byte(aiTestKey), false); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveHostLabel(GroupLabel, 1, "renamed"); err != nil {
		t.Fatal(err)
	}
	read := func() AISettings {
		t.Helper()
		got, err := st.AISettings(ctx, vault)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	current := read()
	if current.Revision != 1 || current.Policy != cfg.Policy || current.BaseURL != cfg.BaseURL || current.Model != cfg.Model ||
		!maps.Equal(current.Hosts, cfg.Hosts) || !maps.Equal(current.Groups, cfg.Groups) {
		t.Fatal("settings or stable policy IDs did not round trip")
	}
	current.Model = "new-model"
	if err := st.SaveAISettings(ctx, vault, current, nil, false); err != nil {
		t.Fatal(err)
	}
	current = read()
	assertAIKey(t, st, vault, current, aiTestKey)
	var old crypto.Envelope
	if err := st.db.QueryRow("SELECT enc_key_dek,enc_key_data FROM ai_settings").Scan(&old.EncDEK, &old.EncSecret); err != nil {
		t.Fatal(err)
	}
	changed := current
	changed.BaseURL += "/other"
	if key, err := st.AIKey(ctx, vault, changed); !errors.Is(err, ErrAISettingsChanged) || key != nil {
		t.Fatal("old key released for a changed base path", err)
	}
	if err := st.SaveAISettings(ctx, vault, changed, nil, false); !errors.Is(err, ErrAIKeyTargetChanged) {
		t.Fatal("old key retained across endpoints", err)
	}
	bad := changed
	bad.Groups = map[int64]string{200: "disabled"}
	if err := st.SaveAISettings(ctx, vault, bad, []byte("replacement"), false); err == nil {
		t.Fatal("saved policy for missing group")
	}
	if after := read(); after.Revision != current.Revision || after.BaseURL != current.BaseURL || !maps.Equal(after.Groups, current.Groups) {
		t.Fatal("failed save changed settings")
	}
	assertAIKey(t, st, vault, current, aiTestKey)
	if err := st.SaveAISettings(ctx, vault, changed, []byte("replacement"), false); err != nil {
		t.Fatal(err)
	}
	current = read()
	assertAIKey(t, st, vault, current, "replacement")
	mustBackupExec(t, st, "UPDATE ai_settings SET enc_key_dek=?,enc_key_data=?", old.EncDEK, old.EncSecret)
	if key, err := st.AIKey(ctx, vault, current); key != nil || !errors.Is(err, crypto.ErrCorruptedCipher) {
		t.Fatal("misbound key accepted", err)
	}
	current.BaseURL = aiTestURL
	if err := st.SaveAISettings(ctx, vault, current, nil, true); err != nil {
		t.Fatal(err)
	}
	current = read()
	assertAIKey(t, st, vault, current, "")
	if err := st.DeleteHost(host.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteHostLabel(GroupLabel, 1); err != nil {
		t.Fatal(err)
	}
	if after := read(); after.Revision <= current.Revision || len(after.Hosts)+len(after.Groups) != 0 {
		t.Fatal("removed source still active")
	}
	if _, err := st.AIKey(ctx, vault, current); !errors.Is(err, ErrAISettingsChanged) {
		t.Fatal("stale keyless settings accepted", err)
	}
}

func TestAISettingsConcurrentSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.db")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	vault := setupTestVault(t, first)
	results := make(chan error, 2)
	for model, st := range map[string]*Store{"first": first, "second": second} {
		go func() {
			cfg := AISettings{Policy: "allow", Model: model, BaseURL: aiTestURL}
			results <- st.SaveAISettings(t.Context(), vault, cfg, []byte(model+"-key"), false)
		}()
	}
	a, b := <-results, <-results
	if (a == nil) == (b == nil) || !errors.Is(errors.Join(a, b), ErrAISettingsChanged) {
		t.Fatalf("expected exactly one settings revision conflict: %v, %v", a, b)
	}
	cfg, err := second.AISettings(t.Context(), vault)
	if err != nil || cfg.Revision != 1 {
		t.Fatal("unexpected revision after race", err)
	}
	assertAIKey(t, first, vault, cfg, cfg.Model+"-key")
}

func TestAISettingsForRouteScopesPoliciesAndProtectsFullSettings(t *testing.T) {
	ctx := t.Context()
	st, vault, host := backupTestSource(t)
	mustBackupExec(t, st, `INSERT INTO host_groups (id,name) VALUES
		(1,'K'),(2,'k'),(3,'K/Σ'),(4,'k/ς/生产'),(5,'K/Σother'),(6,'other'),(7,'K/σ/生产/extra');
		INSERT INTO hosts (id,name,address,username,auth_type) VALUES (2,'other','other.example','user','agent');`)
	cfg := AISettings{Policy: "allow", BaseURL: aiTestURL, Model: aiTestModel,
		Hosts:  map[int64]string{host.ID: "local-only", 2: "disabled"},
		Groups: map[int64]string{1: "disabled", 2: "allow", 3: "local-only", 4: "allow", 5: "disabled", 6: "disabled", 7: "disabled"}}
	if err := st.SaveAISettings(ctx, vault, cfg, []byte(aiTestKey), false); err != nil {
		t.Fatal(err)
	}
	host.GroupID = 4
	route := []Host{host, host}
	scoped, groups, err := st.AISettingsForRoute(ctx, vault, route)
	if err != nil || !maps.Equal(scoped.Hosts, map[int64]string{host.ID: "local-only"}) ||
		!maps.Equal(scoped.Groups, map[int64]string{1: "disabled", 2: "allow", 3: "local-only", 4: "allow"}) {
		t.Fatal("wrong route policy, Unicode ancestor or path boundary", err)
	}
	labels := make(map[int64]string)
	for _, group := range groups {
		labels[group.ID] = group.Name
	}
	if len(groups) != 4 || !maps.Equal(labels, map[int64]string{1: "K", 2: "k", 3: "K/Σ", 4: "k/ς/生产"}) {
		t.Fatal("missing, unrelated or duplicate labels", labels)
	}
	assertAIKey(t, st, vault, scoped, aiTestKey)
	if err := st.SaveAISettings(ctx, vault, scoped, nil, true); !errors.Is(err, errInvalidAISettings) {
		t.Fatal("scoped settings allowed to replace all policies", err)
	}
	full, err := st.AISettings(ctx, vault)
	if err != nil || full.Revision != scoped.Revision || !maps.Equal(full.Groups, cfg.Groups) || !maps.Equal(full.Hosts, cfg.Hosts) {
		t.Fatal("rejected write changed settings", err)
	}
	assertAIKey(t, st, vault, full, aiTestKey)
	if _, _, err := st.AISettingsForRoute(ctx, vault, []Host{host, {GroupID: 99}}); !errors.Is(err, ErrAISettingsChanged) {
		t.Fatal("unknown source group accepted", err)
	}
	// Corruption outside the route must not prevent local or scoped reads.
	mustBackupExec(t, st, "UPDATE ai_source_policies SET enc_policy_dek='broken' WHERE host_id=2 OR group_id IN (5,6,7)")
	if _, err := st.AISettings(ctx, vault); !errors.Is(err, crypto.ErrCorruptedCipher) {
		t.Fatal("full read missed policy corruption", err)
	}
	if _, _, err := st.AISettingsForRoute(ctx, vault, route); err != nil {
		t.Fatal("unrelated policy decrypted", err)
	}
	mustBackupExec(t, st, "UPDATE ai_source_policies SET enc_policy_dek='broken' WHERE group_id=1")
	if _, _, err := st.AISettingsForRoute(ctx, vault, route); !errors.Is(err, crypto.ErrCorruptedCipher) {
		t.Fatal("corrupt ancestor accepted", err)
	}
	local, groups, err := st.AISettingsForRoute(ctx, vault, nil)
	if err != nil || local.Model != cfg.Model || len(local.Groups)+len(local.Hosts)+len(groups) != 0 {
		t.Fatal("local read included remote policies", err)
	}
	if err := st.SaveAISettings(ctx, vault, local, nil, false); !errors.Is(err, errInvalidAISettings) {
		t.Fatal("local snapshot saved as complete settings", err)
	}
}

func TestCheckAIRevisionValidatesVaultAndSkipsDecryption(t *testing.T) {
	ctx := t.Context()
	st, vault, host := backupTestSource(t)
	if err := st.CheckAIRevision(ctx, vault, 0); err != nil {
		t.Fatal("unchanged default rejected", err)
	}
	cfg := AISettings{Policy: "allow", BaseURL: aiTestURL, Model: aiTestModel, Hosts: map[int64]string{host.ID: "local-only"}}
	if err := st.SaveAISettings(ctx, vault, cfg, nil, false); err != nil {
		t.Fatal(err)
	}
	if err := st.CheckAIRevision(ctx, vault, 0); !errors.Is(err, ErrAISettingsChanged) {
		t.Fatal("old revision accepted", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := st.CheckAIRevision(cancelled, vault, 1); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled revision check succeeded", err)
	}
	mustBackupExec(t, st, "UPDATE ai_settings SET enc_config_dek='broken'; UPDATE ai_source_policies SET enc_policy_dek='broken'")
	if err := st.CheckAIRevision(ctx, vault, 1); err != nil {
		t.Fatal("version check opened envelopes", err)
	}
	if err := st.DeleteHost(host.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.CheckAIRevision(ctx, vault, 1); !errors.Is(err, ErrAISettingsChanged) {
		t.Fatal("removed policy left revision valid", err)
	}
	mustBackupExec(t, st, "UPDATE vault_meta SET verifier_b64='changed'")
	if err := st.CheckAIRevision(ctx, vault, 2); !errors.Is(err, ErrVaultChanged) {
		t.Fatal("foreign vault accepted", err)
	}
	vault.Lock()
	if err := st.CheckAIRevision(ctx, vault, 2); !errors.Is(err, crypto.ErrVaultLocked) {
		t.Fatal("locked vault accepted", err)
	}
	if _, _, err := st.AISettingsForRoute(ctx, vault, nil); !errors.Is(err, crypto.ErrVaultLocked) {
		t.Fatal("scoped read succeeded after lock", err)
	}
}

func TestAISettingsVaultLifecycle(t *testing.T) {
	ctx := t.Context()
	st, vault, host := backupTestSource(t)
	cfg := AISettings{Policy: "allow", BaseURL: aiTestURL, Model: aiTestModel, Hosts: map[int64]string{host.ID: "local-only"}}
	if err := st.SaveAISettings(ctx, vault, cfg, []byte(aiTestKey), false); err != nil {
		t.Fatal(err)
	}
	var config, key crypto.Envelope
	if err := st.db.QueryRow(`SELECT enc_config_dek,enc_config_data,enc_key_dek,enc_key_data FROM ai_settings`).
		Scan(&config.EncDEK, &config.EncSecret, &key.EncDEK, &key.EncSecret); err != nil || config.EncDEK == key.EncDEK {
		t.Fatal("expected independent envelopes", err)
	}
	backup := filepath.Join(t.TempDir(), "vault.sshguard")
	if err := st.ExportVault(ctx, vault, backupTestPass, backup); err != nil {
		t.Fatal(err)
	}
	var path string
	if err := st.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	for _, filename := range []string{path, path + "-wal", backup} {
		data, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range []string{aiTestURL, aiTestModel, aiTestKey, "local-only"} {
			if bytes.Contains(data, []byte(marker)) {
				t.Fatalf("plaintext AI data in %s", filepath.Base(filename))
			}
		}
	}
	restored := backupTestStore(t)
	if err := restored.RestoreVault(ctx, backup, backupTestPass, backupTestNext); err != nil {
		t.Fatal(err)
	}
	unlock := func(store *Store) {
		t.Helper()
		meta, err := store.GetVaultMeta()
		if err != nil {
			t.Fatal(err)
		}
		if err := vault.Unlock(backupTestNext, meta); err != nil {
			t.Fatal(err)
		}
	}
	mustBackupExec(t, st, "UPDATE ai_settings SET enc_key_dek='broken'")
	if err := st.RotateVault(ctx, vault, backupTestMaster, backupTestNext); !errors.Is(err, crypto.ErrCorruptedCipher) {
		t.Fatal("invalid wrapper did not abort rotation", err)
	}
	original, err := st.GetHost(host.ID)
	if err != nil || original.EncSecretDEK != host.EncSecretDEK || !vault.IsUnlocked() {
		t.Fatal("rotation was only partially rolled back", err)
	}
	mustBackupExec(t, st, "UPDATE ai_settings SET enc_key_dek=?", key.EncDEK)
	if err := st.RotateVault(ctx, vault, backupTestMaster, backupTestNext); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AISettings(ctx, vault); !errors.Is(err, crypto.ErrVaultLocked) {
		t.Fatal("read settings after lock", err)
	}
	if _, err := st.AIKey(ctx, vault, cfg); !errors.Is(err, crypto.ErrVaultLocked) {
		t.Fatal("read credential after lock", err)
	}
	unlock(st)
	after, err := st.AISettings(ctx, vault)
	if err != nil || after.Model != aiTestModel || !maps.Equal(after.Hosts, cfg.Hosts) {
		t.Fatal("lost settings during rotation", err)
	}
	assertAIKey(t, st, vault, after, aiTestKey)
	var onlyRewrapped bool
	err = st.db.QueryRow(`SELECT enc_config_dek<>? AND enc_config_data=? AND enc_key_dek<>? AND enc_key_data=? FROM ai_settings`,
		config.EncDEK, config.EncSecret, key.EncDEK, key.EncSecret).Scan(&onlyRewrapped)
	if err != nil || !onlyRewrapped {
		t.Fatal("AI rotation must replace wrappers only", err)
	}
	vault.Lock()
	unlock(restored)
	assertAIDefaults(t, restored, vault)
	if _, err := restored.GetHost(host.ID); err != nil {
		t.Fatal("missing original host after restore", err)
	}
}
