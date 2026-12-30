package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"ssh-guard/internal/crypto"
)

func TestInventoryMigrationPreservesLegacyVaultAndPinsEndpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	vault := crypto.NewVault()
	const password = "migration-test-password"
	meta, err := vault.Setup(password)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := vault.EncryptSecret([]byte("ssh-password-for-test"))
	if err != nil {
		t.Fatal(err)
	}
	vault.Lock()
	if _, err := legacy.Exec(legacySchema); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec("INSERT INTO vault_meta (id,salt_b64,verifier_b64) VALUES (1,?,?)", meta.SaltBase64, meta.VerifierBase64); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`
		INSERT INTO hosts (id,name,address,port,username,auth_type,enc_secret_dek,enc_secret_data)
		VALUES (13,'old','legacy.example',2200,'ops','password',?,?)
	`, secret.EncDEK, secret.EncSecret); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`
		INSERT INTO known_hosts (host_id,key_type,fingerprint,public_key_b64)
		VALUES (13,'ssh-ed25519','SHA256:legacy','AAAA')
	`); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		st, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		host, err := st.GetHost(13)
		if err != nil || host.EncSecretDEK != secret.EncDEK || host.EncSecretData != secret.EncSecret {
			t.Fatalf("legacy host or credential changed: %v", err)
		}
		if host.RouteMode != RouteTCPJump || host.IsBastion || host.ForwardAgent {
			t.Fatalf("legacy host bastion defaults unexpected: mode=%q bastion=%v fwd=%v", host.RouteMode, host.IsBastion, host.ForwardAgent)
		}
		if host.RecordingDisabled {
			t.Fatal("legacy hosts must keep recording enabled after migration")
		}
		key, err := st.GetKnownHost(host.ID)
		if err != nil || key.Address != host.Address || key.Port != host.Port || key.Fingerprint != "SHA256:legacy" {
			t.Fatalf("legacy key wasn't bound to the saved endpoint: %+v, %v", key, err)
		}
		savedMeta, err := st.GetVaultMeta()
		if err != nil {
			t.Fatal(err)
		}
		if err := vault.Unlock(password, savedMeta); err != nil {
			t.Fatal(err)
		}
		plain, err := vault.DecryptSecret(&crypto.Envelope{EncDEK: host.EncSecretDEK, EncSecret: host.EncSecretData})
		if err != nil || string(plain) != "ssh-password-for-test" {
			t.Fatalf("legacy credential can't be decrypted: %v", err)
		}
		crypto.Zeroize(plain)
		host.Notes = "metadata edit"
		if err := testCredentialWriter(t, st, vault).UpdateHost(host); err != nil {
			t.Fatal(err)
		}
		if _, err := st.GetKnownHost(host.ID); err != nil {
			t.Fatalf("metadata edit cleared trust: %v", err)
		}
		if i == 1 {
			host.Port++
			if err := testCredentialWriter(t, st, vault).UpdateHost(host); err != nil {
				t.Fatal(err)
			}
			if _, err := st.GetKnownHost(host.ID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("endpoint edit didn't clear trust: %v", err)
			}
			if err := st.UpsertKnownHost(key); !errors.Is(err, ErrNotFound) {
				t.Fatalf("stale approval accepted: %v", err)
			}
		}
		vault.Lock()
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStoreMemoryPragmasCRUDAndShrinkMemory(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "vault.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	var cacheSize int
	if err := st.db.QueryRow("PRAGMA cache_size").Scan(&cacheSize); err != nil {
		t.Fatalf("query PRAGMA cache_size: %v", err)
	}
	if cacheSize != -256 {
		t.Fatalf("expected cache_size=-256, got %d", cacheSize)
	}

	var mmapSize int64
	if err := st.db.QueryRow("PRAGMA mmap_size").Scan(&mmapSize); err != nil {
		t.Fatalf("query PRAGMA mmap_size: %v", err)
	}
	if mmapSize != 0 {
		t.Fatalf("expected mmap_size=0, got %d", mmapSize)
	}

	vault := crypto.NewVault()
	defer vault.Lock()
	meta, err := vault.Setup(backupTestMaster)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(meta); err != nil {
		t.Fatalf("SaveVaultMeta: %v", err)
	}
	gotMeta, err := st.GetVaultMeta()
	if err != nil || gotMeta.SaltBase64 != meta.SaltBase64 {
		t.Fatalf("GetVaultMeta mismatch: got %+v err=%v", gotMeta, err)
	}

	hostID, err := testCredentialWriter(t, st, vault).CreateHost(&Host{
		Name:         "prod-1",
		Address:      "10.0.0.1",
		Port:         22,
		Username:     "ops",
		AuthType:     AuthPassword,
		GuardEnabled: true,
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}

	if err := st.UpsertKnownHost(&KnownHost{
		HostID:          hostID,
		KeyType:         "ssh-ed25519",
		Fingerprint:     "SHA256:testfp",
		PublicKeyBase64: "AAAA",
	}); err != nil {
		t.Fatalf("UpsertKnownHost: %v", err)
	}

	st.AddAuditLog(hostID, "prod-1", "CONNECT", "INFO", "127.0.0.1", "ok")
	now := time.Now()
	if err := st.CreateRecording(&Recording{
		ID:        "rec-1",
		HostID:    hostID,
		HostName:  "prod-1",
		FilePath:  "/tmp/rec-1.cast",
		StartedAt: now,
	}); err != nil {
		t.Fatalf("CreateRecording: %v", err)
	}
	if err := st.FinishRecording("rec-1", now.Add(time.Second), 128); err != nil {
		t.Fatalf("FinishRecording: %v", err)
	}

	if err := st.ShrinkMemory(); err != nil {
		t.Fatalf("ShrinkMemory failed: %v", err)
	}

	hosts, err := st.ListHosts()
	if err != nil || len(hosts) != 1 || hosts[0].Name != "prod-1" {
		t.Fatalf("ListHosts after ShrinkMemory failed: hosts=%+v err=%v", hosts, err)
	}
	if err := st.DeleteHost(hostID); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}
}

func TestBastionRouteFieldsBackupRestoreAndRotate(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "vault.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vault := crypto.NewVault()
	const oldMaster = "old-master-password-1"
	const newMaster = "new-master-password-2"
	const backupPass = "backup-password-3"
	meta, err := vault.Setup(oldMaster)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(meta); err != nil {
		t.Fatal(err)
	}

	sec, err := vault.EncryptSecret([]byte("jump-primary-pass"))
	if err != nil {
		t.Fatal(err)
	}
	ptySec, err := vault.EncryptSecret([]byte("bastion-second-pass"))
	if err != nil {
		t.Fatal(err)
	}
	ptyTOTP, err := vault.EncryptSecret([]byte("JBSWY3DPEHPK3PXP"))
	if err != nil {
		t.Fatal(err)
	}

	bastionID, err := testCredentialWriter(t, st, vault).CreateHost(&Host{
		Name:          "bastion-1",
		Address:       "bastion.example.com",
		Port:          22,
		Username:      "ops",
		AuthType:      AuthPassword,
		EncSecretDEK:  sec.EncDEK,
		EncSecretData: sec.EncSecret,
		GuardEnabled:  true,
		RouteMode:     RouteProxyCommand,
		IsBastion:     true,
		ForwardAgent:  true,
		ProxyCmdBin:   "cloudflared",
		ProxyCmdArgs:  []string{"access", "ssh", "--hostname", "%h"},
	})
	if err != nil {
		t.Fatalf("create bastion: %v", err)
	}

	targetID, err := testCredentialWriter(t, st, vault).CreateHost(&Host{
		Name:             "internal-app",
		Address:          "10.10.0.5",
		Port:             22,
		Username:         "deploy",
		AuthType:         AuthPassword,
		EncSecretDEK:     sec.EncDEK,
		EncSecretData:    sec.EncSecret,
		EncPTYSecretDEK:  ptySec.EncDEK,
		EncPTYSecretData: ptySec.EncSecret,
		EncPTYTOTPDEK:    ptyTOTP.EncDEK,
		EncPTYTOTPData:   ptyTOTP.EncSecret,
		GuardEnabled:     true,
		RouteMode:        RoutePTYJump,
		JumpIDs:          []int64{bastionID},
		PTYJumpConfig:    `{"template":"jumpserver_direct","target_prompt_regex":"[$#]\\s*$"}`,
	})
	if err != nil {
		t.Fatalf("create pty target: %v", err)
	}

	gotBastion, err := st.GetHost(bastionID)
	if err != nil || !gotBastion.IsBastion || !gotBastion.ForwardAgent || gotBastion.RouteMode != RouteProxyCommand || gotBastion.ProxyCmdBin != "cloudflared" || len(gotBastion.ProxyCmdArgs) != 4 {
		t.Fatalf("unexpected bastion roundtrip: %+v err=%v", gotBastion, err)
	}
	gotTarget, err := st.GetHost(targetID)
	if err != nil || gotTarget.RouteMode != RoutePTYJump || !gotTarget.HasPTYSecret || !gotTarget.HasPTYTOTP {
		t.Fatalf("unexpected target roundtrip: %+v err=%v", gotTarget, err)
	}

	// Backup & Restore into pristine store
	backupPath := filepath.Join(dir, "bastion.sgbak")
	if err := st.ExportVault(ctx, vault, backupPass, backupPath); err != nil {
		t.Fatalf("ExportVault: %v", err)
	}
	restored, err := Open(filepath.Join(dir, "restored.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if err := restored.RestoreVault(ctx, backupPath, backupPass, newMaster); err != nil {
		t.Fatalf("RestoreVault: %v", err)
	}
	rv := crypto.NewVault()
	rmeta, err := restored.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	if err := rv.Unlock(newMaster, rmeta); err != nil {
		t.Fatalf("unlock restored: %v", err)
	}
	defer rv.Lock()
	rt, err := restored.GetHost(targetID)
	if err != nil {
		t.Fatal(err)
	}
	if rt.RouteMode != RoutePTYJump || rt.PTYJumpConfig != gotTarget.PTYJumpConfig {
		t.Fatalf("restored pty config mismatch: %+v", rt)
	}
	plainPTY, err := rv.DecryptSecret(&crypto.Envelope{EncDEK: rt.EncPTYSecretDEK, EncSecret: rt.EncPTYSecretData})
	if err != nil || string(plainPTY) != "bastion-second-pass" {
		t.Fatalf("decrypt restored pty secret: %q err=%v", plainPTY, err)
	}
	crypto.Zeroize(plainPTY)
	plainTOTP, err := rv.DecryptSecret(&crypto.Envelope{EncDEK: rt.EncPTYTOTPDEK, EncSecret: rt.EncPTYTOTPData})
	if err != nil || string(plainTOTP) != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("decrypt restored pty totp: %q err=%v", plainTOTP, err)
	}
	crypto.Zeroize(plainTOTP)

	// Atomic master password rotation on original store
	if err := st.RotateVault(ctx, vault, oldMaster, newMaster); err != nil {
		t.Fatalf("RotateVault: %v", err)
	}
	rotMeta, err := st.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	v2 := crypto.NewVault()
	if err := v2.Unlock(oldMaster, rotMeta); err == nil {
		t.Fatalf("old master password should no longer unlock rotated vault")
	}
	if err := v2.Unlock(newMaster, rotMeta); err != nil {
		t.Fatalf("new master password unlock failed: %v", err)
	}
	defer v2.Lock()
	rotTarget, err := st.GetHost(targetID)
	if err != nil {
		t.Fatal(err)
	}
	rotSec, err := v2.DecryptSecret(&crypto.Envelope{EncDEK: rotTarget.EncPTYSecretDEK, EncSecret: rotTarget.EncPTYSecretData})
	if err != nil || string(rotSec) != "bastion-second-pass" {
		t.Fatalf("decrypt rotated pty secret failed: %q err=%v", rotSec, err)
	}
	crypto.Zeroize(rotSec)
	rotTOTP, err := v2.DecryptSecret(&crypto.Envelope{EncDEK: rotTarget.EncPTYTOTPDEK, EncSecret: rotTarget.EncPTYTOTPData})
	if err != nil || string(rotTOTP) != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("decrypt rotated pty totp failed: %q err=%v", rotTOTP, err)
	}
	crypto.Zeroize(rotTOTP)
}

func TestHostRecordingOptOutPersistsAndSurvivesBackup(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "vault.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vault := crypto.NewVault()
	const oldMaster = "recording-old-master-1"
	const newMaster = "recording-new-master-2"
	const backupPass = "recording-backup-pass-3"
	meta, err := vault.Setup(oldMaster)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(meta); err != nil {
		t.Fatal(err)
	}
	sec, err := vault.EncryptSecret([]byte("host-pass"))
	if err != nil {
		t.Fatal(err)
	}

	hostID, err := testCredentialWriter(t, st, vault).CreateHost(&Host{
		Name:              "quiet-host",
		Address:           "10.0.0.9",
		Port:              22,
		Username:          "ops",
		AuthType:          AuthPassword,
		EncSecretDEK:      sec.EncDEK,
		EncSecretData:     sec.EncSecret,
		GuardEnabled:      true,
		RecordingDisabled: true,
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	got, err := st.GetHost(hostID)
	if err != nil || !got.RecordingDisabled {
		t.Fatalf("recording opt-out not stored: %+v err=%v", got, err)
	}

	got.RecordingDisabled = false
	if err := testCredentialWriter(t, st, vault).UpdateHost(got); err != nil {
		t.Fatalf("UpdateHost: %v", err)
	}
	got, err = st.GetHost(hostID)
	if err != nil || got.RecordingDisabled {
		t.Fatalf("recording opt-out not cleared: %+v err=%v", got, err)
	}
	got.RecordingDisabled = true
	if err := testCredentialWriter(t, st, vault).UpdateHost(got); err != nil {
		t.Fatal(err)
	}

	backupPath := filepath.Join(dir, "recording.sgbak")
	if err := st.ExportVault(ctx, vault, backupPass, backupPath); err != nil {
		t.Fatalf("ExportVault: %v", err)
	}
	restored, err := Open(filepath.Join(dir, "restored.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if err := restored.RestoreVault(ctx, backupPath, backupPass, newMaster); err != nil {
		t.Fatalf("RestoreVault: %v", err)
	}
	restoredHost, err := restored.GetHost(hostID)
	if err != nil {
		t.Fatal(err)
	}
	if !restoredHost.RecordingDisabled {
		t.Fatalf("recording opt-out lost in backup restore: %+v", restoredHost)
	}
}
