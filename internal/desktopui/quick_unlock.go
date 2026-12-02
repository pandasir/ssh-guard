package desktopui

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

const quickKeyBytes = 32

var (
	errQuickUnavailable = errors.New("Touch ID 或受保护的钥匙串不可用")
	errQuickMissing     = errors.New("受保护的快捷解锁凭证已失效")
	errQuickExpired     = errors.New("Touch ID 快捷解锁已到期，请使用主密码")
)

type quickUnlockPlatform interface {
	clockNow() (boot string, now time.Duration, err error)
	biometry() (state string, err error)
	protect(ctx context.Context, id string, key []byte) error
	unprotect(ctx context.Context, id string) ([]byte, error)
	remove(id string) error
}

type quickUnlockJob struct {
	cancel context.CancelFunc
	done   chan struct{}
	key    []byte // handed to the UI only after done is closed
}

func quickUnlockScope(dir string) string {
	path, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s", os.Getuid(), path))
	return hex.EncodeToString(h[:])
}

func quickUnlockBinding(r store.QuickUnlock, meta crypto.VaultMeta) [32]byte {
	fields, _ := json.Marshal([]string{"ssh-guard-quick-unlock-v1", r.ID, r.Scope, r.Boot,
		fmt.Sprint(int64(r.Verified)), r.Biometry, meta.SaltBase64, meta.VerifierBase64})
	return sha256.Sum256(fields)
}

func (a *App) quickTimeValid(r store.QuickUnlock) bool {
	boot, now, err := a.quickPlatform.clockNow()
	return err == nil && boot != "" && boot == r.Boot && r.Verified > 0 && now >= r.Verified && now-r.Verified < DefaultMaxLifetime
}

func (a *App) checkQuickUnlock(r store.QuickUnlock) error {
	if !a.quickTimeValid(r) {
		return errQuickExpired
	}
	state, err := a.quickPlatform.biometry()
	if err != nil {
		return err
	}
	if state == "" || state != r.Biometry {
		return errQuickMissing
	}
	return nil
}

func (a *App) reloadQuickUnlock() {
	if a.quickScope == "" || a.quickPlatform == nil {
		return
	}
	r, err := a.store.QuickUnlock(a.quickScope)
	a.quickEnabled = err == nil
	a.quickReady = a.quickEnabled && a.quickTimeValid(r)
}

func (a *App) cleanQuickUnlock() error {
	if a.quickScope == "" || a.quickPlatform == nil {
		return nil
	}
	if boot, now, err := a.quickPlatform.clockNow(); err == nil {
		if err := a.store.ExpirePendingQuickUnlock(a.quickScope, boot, now-DefaultMaxLifetime); err != nil {
			return err
		}
	}
	ids, err := a.store.RevokedQuickUnlock(a.quickScope)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if removeErr := a.quickPlatform.remove(id); removeErr != nil {
			err = errors.Join(err, removeErr)
			continue
		}
		err = errors.Join(err, a.store.ForgetRevokedQuickUnlock(a.quickScope, id))
	}
	return err
}

func (a *App) cleanupQuickUnlockWithNotice() {
	if err := a.cleanQuickUnlock(); err != nil {
		a.pushToast("钥匙串清理待重试", err.Error(), "error")
	}
}

func (a *App) cancelQuickUnlock() {
	if job := a.quickJob; job != nil {
		a.quickJob = nil
		job.cancel()
		<-job.done
		crypto.Zeroize(job.key)
		job.key = nil
	}
}

func (a *App) beginQuickUnlockJob(work func(context.Context, *quickUnlockJob) error, finish func(*quickUnlockJob, error)) {
	ctx, cancel := context.WithCancel(context.Background())
	job := &quickUnlockJob{cancel: cancel, done: make(chan struct{})}
	a.quickJob = job
	go func() {
		err := work(ctx, job)
		close(job.done)
		a.runUI(func() {
			if a.quickJob != job {
				return
			}
			defer cancel()
			defer func() { crypto.Zeroize(job.key); job.key = nil }()
			a.quickJob = nil
			finish(job, err)
		})
	}()
}

func (a *App) enrollQuickUnlock(ctx context.Context, password string) error {
	revision, err := a.vault.Revision()
	if err != nil {
		return err
	}
	meta, err := a.vault.MetadataAt(revision)
	if err != nil {
		return err
	}
	verifiedVault := crypto.NewVault()
	defer verifiedVault.Lock()
	if err := verifiedVault.Unlock(password, &meta); err != nil {
		return err
	}
	password = ""
	boot, now, err := a.quickPlatform.clockNow()
	if err != nil || boot == "" || now <= 0 {
		return errQuickUnavailable
	}
	state, err := a.quickPlatform.biometry()
	if err != nil || state == "" {
		return errQuickUnavailable
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	key := make([]byte, quickKeyBytes)
	defer crypto.Zeroize(key)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	r := store.QuickUnlock{ID: hex.EncodeToString(id[:]), Scope: a.quickScope, Boot: boot, Verified: now, Biometry: state}
	r.Sealed, err = verifiedVault.SealQuickUnlock(key, quickUnlockBinding(r, meta))
	verifiedVault.Lock()
	if err != nil {
		return err
	}
	if err := a.store.ReserveQuickUnlock(ctx, r); err != nil {
		return err
	}
	activated := false
	defer func() {
		if !activated {
			_ = a.store.RevokeQuickUnlock(r.Scope, r.ID)
			if a.quickPlatform.remove(r.ID) == nil {
				_ = a.store.ForgetRevokedQuickUnlock(r.Scope, r.ID)
			}
		}
	}()
	if err := a.quickPlatform.protect(ctx, r.ID, key); err != nil {
		return err
	}
	confirmed, err := a.quickPlatform.unprotect(ctx, r.ID)
	defer crypto.Zeroize(confirmed)
	if err != nil {
		return err
	}
	if !bytes.Equal(confirmed, key) {
		return errQuickUnavailable
	}
	if err := a.checkQuickUnlock(r); err != nil {
		return err
	}
	if err := a.store.ActivateQuickUnlock(ctx, r.ID, r.Scope, a.vault, revision); err != nil {
		return err
	}
	activated = true
	return nil
}

func (a *App) startQuickUnlock() {
	if a.unlocked || a.vaultDialog != nil || a.quickJob != nil || !a.quickReady {
		return
	}
	a.clearUnlockInputs()
	a.unlockErr, a.unlockInfo = "", ""
	r, err := a.store.QuickUnlock(a.quickScope)
	if err != nil {
		a.reloadQuickUnlock()
		a.unlockErr = "Touch ID 凭证不可用，请使用主密码。"
		return
	}
	meta, err := a.store.GetVaultMeta()
	if err != nil {
		a.unlockErr = "请使用主密码解锁。"
		return
	}
	a.beginQuickUnlockJob(func(ctx context.Context, job *quickUnlockJob) error {
		if err := a.checkQuickUnlock(r); err != nil {
			return err
		}
		var err error
		job.key, err = a.quickPlatform.unprotect(ctx, r.ID)
		return err
	}, func(job *quickUnlockJob, err error) {
		if err == nil {
			err = a.checkQuickUnlock(r)
		}
		if err == nil {
			err = a.store.UseQuickUnlock(r, *meta, func() error {
				if !a.quickTimeValid(r) {
					return errQuickExpired
				}
				return a.vault.UnlockQuick(job.key, r.Sealed, quickUnlockBinding(r, *meta), meta)
			})
		}
		if err != nil {
			if errors.Is(err, errQuickExpired) || errors.Is(err, errQuickMissing) || errors.Is(err, crypto.ErrCorruptedCipher) || errors.Is(err, store.ErrVaultChanged) {
				if a.store.RevokeQuickUnlock(r.Scope, r.ID) == nil {
					a.cleanupQuickUnlockWithNotice()
				}
				a.reloadQuickUnlock()
			}
			a.unlockErr = "Touch ID 未能解锁，请使用主密码。"
			return
		}
		a.store.AddAuditLog(0, "Vault", "VAULT_UNLOCK", "INFO", "desktop-local", "使用 Touch ID 解锁凭证库")
		a.finishUnlock(func() bool { return a.quickTimeValid(r) })
	})
}

func (a *App) submitQuickUnlockSettings(d *vaultDialog) {
	if a.vaultDialog != d || a.quickJob != nil || d.current == "" {
		return
	}
	password := d.current
	d.clearInputs()
	d.err = ""
	a.touchActivity()
	a.beginQuickUnlockJob(func(ctx context.Context, _ *quickUnlockJob) error {
		defer func() { password = "" }()
		return a.enrollQuickUnlock(ctx, password)
	}, func(_ *quickUnlockJob, err error) {
		if errors.Is(err, crypto.ErrInvalidMasterKey) {
			d.err = "当前主密码错误。"
		} else if err != nil {
			d.err = err.Error()
		} else {
			a.reloadQuickUnlock()
			a.cleanupQuickUnlockWithNotice()
			a.closeVaultDialog()
			a.pushToast("Touch ID 已开启", "", "success")
		}
	})
}

func (a *App) renderQuickUnlockSettings(c *ui.Context, d *vaultDialog) {
	modal := ui.DialogBase(c.Key("touch-id-settings"), &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 450)
		ui.Text(c, "Touch ID 快捷解锁").FontSize(16).Bold().TextColor(colTextPrimary)
		if a.quickEnabled {
			label := "已开启"
			if !a.quickReady {
				label = "已到期"
			}
			ui.Text(c, label).TextColor(colTextSecondary)
			if dangerActionButton(c, "关闭快捷解锁", 5, 10).Clicked() {
				if err := a.store.RevokeQuickUnlock(a.quickScope, ""); err != nil {
					d.err = err.Error()
				} else {
					a.reloadQuickUnlock()
					d.err = ""
					a.cleanupQuickUnlockWithNotice()
				}
			}
		}
		if a.quickJob == nil {
			ui.Field(c, "当前主密码", func() {
				if ui.TextInput(c.Key(d.inputKey), &d.current).Password().AutoFocus().Submitted() {
					a.submitQuickUnlockSettings(d)
				}
			})
			label := "启用 Touch ID"
			if a.quickEnabled {
				label = "重新启用 Touch ID"
			}
			if glowPrimaryButton(c, label, 5, 10).Disabled(d.current == "").Clicked() {
				a.submitQuickUnlockSettings(d)
			}
		} else {
			ui.Text(c, "正在验证…").TextColor(colTextMuted)
		}
		if d.err != "" {
			ui.Text(c, d.err).TextColor(colDanger)
		}
		if subtleButton(c, "关闭", 5, 10).Clicked() {
			d.open = false
		}
	})
	if modal.Dismissed() || !d.open {
		a.closeVaultDialog()
	}
}
