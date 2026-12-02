package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"ssh-guard/internal/crypto"
)

func TestV130UpgradePreservesMasterPasswordVault(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		version int
	}{
		{"v1.2.0", 12},
		{"development-with-quick-unlock", 14},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "vault.db")
			makeV110Database(t, path)
			legacy, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer legacy.Close()
			st := &Store{db: legacy}
			for _, migration := range migrations[7:fixture.version] {
				mustBackupExec(t, st, migration)
			}
			mustBackupExec(t, st, fmt.Sprintf("PRAGMA user_version = %d", fixture.version))

			vault := crypto.NewVault()
			defer vault.Lock()
			meta, err := vault.Setup(backupTestMaster)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.SaveVaultMeta(meta); err != nil {
				t.Fatal(err)
			}
			const secret = "fixture-host-password"
			wrapped, err := vault.EncryptSecret([]byte(secret))
			if err != nil {
				t.Fatal(err)
			}
			mustBackupExec(t, st, `UPDATE hosts SET enc_secret_dek=?, enc_secret_data=?, ssh_key_id=NULL WHERE id=1`, wrapped.EncDEK, wrapped.EncSecret)
			mustBackupExec(t, st, `DELETE FROM ssh_keys WHERE id=1`)
			if fixture.version == 14 {
				mustBackupExec(t, st, `INSERT INTO vault_quick_unlock VALUES ('0123456789abcdef0123456789abcdef', 'test', 'boot', 1, 'biometry', X'1234', 'active')`)
			}
			vault.Lock()
			if err := legacy.Close(); err != nil {
				t.Fatal(err)
			}

			upgraded, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer upgraded.Close()
			var tableExists bool
			err = upgraded.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='vault_quick_unlock')`).Scan(&tableExists)
			if err != nil || tableExists {
				t.Fatalf("obsolete credential table is present: %v, %v", tableExists, err)
			}
			checkSecret := func(s *Store, password string) {
				t.Helper()
				meta, err := s.GetVaultMeta()
				if err != nil {
					t.Fatal(err)
				}
				if err := vault.Unlock(password, meta); err != nil {
					t.Fatal(err)
				}
				host, err := s.GetHost(1)
				if err != nil {
					t.Fatal(err)
				}
				assertBackupSecret(t, vault, crypto.Envelope{EncDEK: host.EncSecretDEK, EncSecret: host.EncSecretData}, secret)
			}
			checkSecret(upgraded, backupTestMaster)
			if err := upgraded.RotateVault(t.Context(), vault, backupTestMaster, backupTestNext); err != nil {
				t.Fatal(err)
			}
			checkSecret(upgraded, backupTestNext)
			backup := filepath.Join(t.TempDir(), "vault.sshguard")
			if err := upgraded.ExportVault(t.Context(), vault, backupTestPass, backup); err != nil {
				t.Fatal(err)
			}
			restored := backupTestStore(t)
			if err := restored.RestoreVault(t.Context(), backup, backupTestPass, backupTestMaster); err != nil {
				t.Fatal(err)
			}
			checkSecret(restored, backupTestMaster)
		})
	}
}
