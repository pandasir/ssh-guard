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
		vault.Lock()
		host.Notes = "metadata edit"
		if err := st.UpdateHost(host); err != nil {
			t.Fatal(err)
		}
		if _, err := st.GetKnownHost(host.ID); err != nil {
			t.Fatalf("metadata edit cleared trust: %v", err)
		}
		if i == 1 {
			host.Port++
			if err := st.UpdateHost(host); err != nil {
				t.Fatal(err)
			}
			if _, err := st.GetKnownHost(host.ID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("endpoint edit didn't clear trust: %v", err)
			}
			if err := st.UpsertKnownHost(key); !errors.Is(err, ErrNotFound) {
				t.Fatalf("stale approval accepted: %v", err)
			}
		}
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

	meta := &crypto.VaultMeta{SaltBase64: "c2FsdA==", VerifierBase64: "dmVyaWZpZXI="}
	if err := st.SaveVaultMeta(meta); err != nil {
		t.Fatalf("SaveVaultMeta: %v", err)
	}
	gotMeta, err := st.GetVaultMeta()
	if err != nil || gotMeta.SaltBase64 != meta.SaltBase64 {
		t.Fatalf("GetVaultMeta mismatch: got %+v err=%v", gotMeta, err)
	}

	hostID, err := st.CreateHost(&Host{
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
