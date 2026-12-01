package store

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"ssh-guard/internal/crypto"
)

const MaxGuardRules = 128
const MaxGuardPatternBytes = 4096

type GuardRule struct {
	ID      int64
	Name    string
	Action  string
	Pattern string
}

func (s *Store) SaveGuardRule(ctx context.Context, vault *crypto.Vault, rule GuardRule) error {
	rule.Name = strings.TrimSpace(rule.Name)
	if rule.ID < 0 || rule.Name == "" || len(rule.Name) > 256 || (rule.Action != "block" && rule.Action != "confirm") || len(rule.Pattern) == 0 || len(rule.Pattern) > MaxGuardPatternBytes {
		return errors.New("规则名称、动作或表达式无效")
	}
	if _, err := regexp.Compile(rule.Pattern); err != nil {
		return err
	}
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	env, err := vault.EncryptSecret([]byte(rule.Pattern))
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if rule.ID == 0 {
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM guard_rules").Scan(&count); err != nil {
			return err
		}
		if count >= MaxGuardRules {
			return errors.New("自定义规则数量已达上限")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO guard_rules(name,action,enc_pattern_dek,enc_pattern_data) VALUES (?,?,?,?)`, rule.Name, rule.Action, env.EncDEK, env.EncSecret)
	} else {
		var result sql.Result
		result, err = tx.ExecContext(ctx, `UPDATE guard_rules SET name=?,action=?,enc_pattern_dek=?,enc_pattern_data=? WHERE id=?`, rule.Name, rule.Action, env.EncDEK, env.EncSecret, rule.ID)
		if err == nil {
			var count int64
			count, err = result.RowsAffected()
			if err == nil && count != 1 {
				err = ErrNotFound
			}
		}
	}
	if err != nil {
		return err
	}
	return vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func (s *Store) ListGuardRules(ctx context.Context, vault *crypto.Vault) ([]GuardRule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,action,enc_pattern_dek,enc_pattern_data FROM guard_rules ORDER BY id LIMIT ?`, MaxGuardRules+1)
	if err != nil {
		return nil, err
	}
	type encryptedRule struct {
		GuardRule
		envelope crypto.Envelope
	}
	var encrypted []encryptedRule
	for rows.Next() {
		var item encryptedRule
		if err := rows.Scan(&item.ID, &item.Name, &item.Action, &item.envelope.EncDEK, &item.envelope.EncSecret); err != nil {
			rows.Close()
			return nil, err
		}
		encrypted = append(encrypted, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(encrypted) > MaxGuardRules {
		return nil, errors.New("自定义规则数量超过上限")
	}
	result := make([]GuardRule, 0, len(encrypted))
	for _, item := range encrypted {
		plain, err := vault.DecryptSecret(&item.envelope)
		if err != nil {
			return nil, err
		}
		item.Pattern = string(plain)
		crypto.Zeroize(plain)
		if len(item.Pattern) == 0 || len(item.Pattern) > MaxGuardPatternBytes {
			return nil, errors.New("规则表达式无效")
		}
		if _, err := regexp.Compile(item.Pattern); err != nil {
			return nil, err
		}
		result = append(result, item.GuardRule)
	}
	return result, nil
}

func (s *Store) DeleteGuardRule(ctx context.Context, vault *crypto.Vault, id int64) error {
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM guard_rule_exceptions WHERE rule_id=?`, "custom:"+strconv.FormatInt(id, 10)); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM guard_rules WHERE id=?`, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrNotFound
	}
	return vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func (s *Store) GuardBuiltinActions(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rule_id,action FROM guard_builtin_actions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]string)
	for rows.Next() {
		var id, action string
		if err := rows.Scan(&id, &action); err != nil {
			return nil, err
		}
		result[id] = action
	}
	return result, rows.Err()
}

func (s *Store) SetGuardBuiltinAction(ctx context.Context, vault *crypto.Vault, id, action string) error {
	if id == "" || len(id) > 128 || (action != "block" && action != "confirm") {
		return errors.New("内置规则设置无效")
	}
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO guard_builtin_actions(rule_id,action) VALUES (?,?) ON CONFLICT(rule_id) DO UPDATE SET action=excluded.action`, id, action); err != nil {
		return err
	}
	return vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func (s *Store) GuardExceptions(ctx context.Context, hostID int64) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rule_id FROM guard_rule_exceptions WHERE host_id=?`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	return result, rows.Err()
}

func (s *Store) SetGuardException(ctx context.Context, vault *crypto.Vault, hostID int64, id string, exempt bool) error {
	if hostID <= 0 || id == "" || len(id) > 128 {
		return errors.New("主机规则例外无效")
	}
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if exempt {
		_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO guard_rule_exceptions(host_id,rule_id) VALUES (?,?)`, hostID, id)
	} else {
		_, err = tx.ExecContext(ctx, `DELETE FROM guard_rule_exceptions WHERE host_id=? AND rule_id=?`, hostID, id)
	}
	if err != nil {
		return err
	}
	return vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return tx.Commit()
	})
}
