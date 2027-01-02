package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// RemediationAudit retains recovery coordinates, never commands, user prompts,
// configuration contents or server output. Paths use the existing audit columns.
type RemediationAudit struct {
	TaskID, OperationID, SessionID string    `json:"-"`
	Path, BackupPath               string    `json:"-"`
	HostID                         int64     `json:"-"`
	StartedAt                      time.Time `json:"-"`
	FinishedAt                     time.Time `json:"-"`
	Status                         string    `json:"-"`
	Step                           int       `json:"step"`
	Version                        int       `json:"version"`
	Kind                           string    `json:"kind"`
	Service                        string    `json:"service,omitempty"`
	Upstream                       string    `json:"upstream,omitempty"`
	LogPath                        string    `json:"log_path,omitempty"`
	Route                          string    `json:"route,omitempty"`
	WindowSeconds                  int       `json:"window_seconds,omitempty"`
	MinRequests                    int       `json:"min_requests,omitempty"`
	ConfigPath                     string    `json:"config_path,omitempty"`
	BeforeDigest                   string    `json:"before,omitempty"`
	AfterDigest                    string    `json:"after,omitempty"`
	Mode                           uint32    `json:"mode,omitempty"`
	UID                            uint32    `json:"uid,omitempty"`
	GID                            uint32    `json:"gid,omitempty"`
	Port                           int       `json:"port,omitempty"`
	PreviousPort                   int       `json:"previous_port,omitempty"`
}

var (
	ErrRemediationUnresolved = errors.New("存在未核实的变更，请先核对当前状态")
	ErrRemediationInvalid    = errors.New("变更记录或目标已失效")
	remediationDigest        = regexp.MustCompile("^[a-f0-9]{64}$")
	remediationService       = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.@-]{0,127}$")
	remediationRoute         = regexp.MustCompile("^/[A-Za-z0-9/._-]*$")
)

func validRemediationPath(value string) bool {
	return len(value) <= 4096 && path.IsAbs(value) && value != "/" && path.Clean(value) == value && utf8.ValidString(value) &&
		!strings.ContainsFunc(value, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
		})
}

// ValidRemediationRoute accepts a route identifier without request parameters,
// an authority, escaped components or shell metacharacters in persistent audit.
func ValidRemediationRoute(route string) bool {
	return len(route) <= 1024 && remediationRoute.MatchString(route) && path.Clean(route) == route
}

func (r RemediationAudit) valid() bool {
	if !diagnosticID.MatchString(r.TaskID) || !diagnosticID.MatchString(r.OperationID) || !diagnosticID.MatchString(r.SessionID) ||
		r.Step < 1 || r.Step > 12 || r.Version < 1 || r.Mode > 0777 || r.Port < 0 || r.Port > 65535 || r.PreviousPort < 0 || r.PreviousPort > 65535 ||
		r.Service != "" && !remediationService.MatchString(r.Service) || r.BeforeDigest != "" && !remediationDigest.MatchString(r.BeforeDigest) ||
		r.AfterDigest != "" && !remediationDigest.MatchString(r.AfterDigest) {
		return false
	}
	if r.Upstream != "" && !remediationService.MatchString(r.Upstream) || r.WindowSeconds < 0 || r.WindowSeconds > 300 || r.MinRequests < 0 || r.MinRequests > 1000 ||
		r.Route != "" && !ValidRemediationRoute(r.Route) {
		return false
	}
	for _, name := range []string{r.Path, r.BackupPath, r.ConfigPath, r.LogPath} {
		if name != "" && !validRemediationPath(name) {
			return false
		}
	}
	switch r.Kind {
	case "save", "rollback":
		return r.Path != "" && r.BackupPath != "" && r.Path != r.BackupPath && r.BeforeDigest != "" && r.AfterDigest != ""
	case "backup", "cleanup":
		return r.BackupPath != ""
	case "validate":
		return r.ConfigPath != ""
	case "reload", "restart", "status":
		return r.Service != ""
	case "inspect", "verify":
		return true
	default:
		return false
	}
}

func (r RemediationAudit) mutating() bool {
	switch r.Kind {
	case "save", "rollback", "backup", "cleanup", "reload", "restart":
		return true
	}
	return false
}

// Reconnecting may change the session ID. Recovery still requires the same
// saved target, account and trusted key. The task validates the full live route.
func remediationTarget(h Host) string {
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%d/%q/%d/%q/%q", h.ID, h.Address, h.Port, h.Username, h.KnownHostFP)))
}

func currentRemediationHost(ctx context.Context, tx *immediateTx, host Host) (*Host, error) {
	current, err := scanHost(tx.QueryRowContext(ctx, hostFullQuery+" WHERE h.id=?", host.ID))
	if err != nil {
		return nil, err
	}
	if !host.SameSSHRoute(*current) || current.KnownHostFP == "" || host.KnownHostFP != "" && current.KnownHostFP != host.KnownHostFP || host.GroupID != current.GroupID {
		return nil, ErrRemediationInvalid
	}
	return current, nil
}

func (r RemediationAudit) metadata(target string) ([]byte, error) {
	return json.Marshal(struct {
		RemediationAudit
		Target   string `json:"target"`
		Unit     string `json:"unit,omitempty"`
		Mutation bool   `json:"mutation"`
	}{r, target, strings.TrimSuffix(r.Service, ".service"), r.mutating()})
}

// BeginRemediation reserves the task step and checks outstanding writes in
// the same transaction. A second window cannot race an unresolved mutation.
func (s *Store) BeginRemediation(ctx context.Context, host Host, r RemediationAudit) error {
	if !r.valid() || r.HostID != 0 && r.HostID != host.ID || r.Status != "" {
		return ErrRemediationInvalid
	}
	tx, err := s.beginImmediateTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := currentRemediationHost(ctx, tx, host)
	if err != nil {
		return err
	}
	target := remediationTarget(*current)
	var duplicate bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit_logs WHERE host_id=? AND event_type='AI_REMEDIATION'
		AND batch_id=? AND item_id=? AND json_extract(detail,'$.version')=?)`, host.ID, r.TaskID, strconv.Itoa(r.Step), r.Version).Scan(&duplicate)
	if err != nil {
		return err
	}
	if duplicate {
		return ErrRemediationInvalid
	}
	if r.mutating() {
		var blocked bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit_logs WHERE host_id=? AND event_type='AI_REMEDIATION'
			AND json_extract(detail,'$.target')=? AND result IN ('pending','unknown') AND json_extract(detail,'$.mutation')=1
			AND ((remote_path<>'' AND remote_path IN (?,?)) OR (target_path<>'' AND target_path IN (?,?)) OR
				(?<>'' AND json_extract(detail,'$.unit')=?)))`, host.ID, target, r.Path, r.BackupPath, r.Path, r.BackupPath, r.Service, strings.TrimSuffix(r.Service, ".service")).Scan(&blocked)
		if err != nil {
			return err
		}
		if blocked {
			return ErrRemediationUnresolved
		}
	}
	detail, err := r.metadata(target)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs
		(host_id,host_name,event_type,client_ip,detail,operation_id,session_id,batch_id,item_id,remote_path,target_path,result,reason,operation_owner)
		VALUES(?,?,'AI_REMEDIATION','desktop-local',?,?,?,?,?,?,?,'pending','approved',?)`,
		host.ID, current.Name, string(detail), r.OperationID, r.SessionID, r.TaskID, strconv.Itoa(r.Step), r.Path, r.BackupPath, s.auditOwner)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return tx.Commit()
}

func oneRemediation(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}

// ClaimRemediationFile binds the entire approved file revision and backup to
// one publication. Subsequent SFTP suboperations carry the same parent ID.
func (s *Store) ClaimRemediationFile(ctx context.Context, host Host, r RemediationAudit) error {
	if !r.valid() || (r.Kind != "save" && r.Kind != "rollback" && r.Kind != "cleanup") {
		return ErrRemediationInvalid
	}
	tx, err := s.beginImmediateTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := currentRemediationHost(ctx, tx, host)
	if err != nil {
		return err
	}
	detail, err := r.metadata(remediationTarget(*current))
	if err != nil {
		return err
	}
	err = oneRemediation(tx.ExecContext(ctx, `UPDATE audit_logs SET reason='dispatched'
		WHERE operation_id=? AND operation_owner=? AND event_type='AI_REMEDIATION' AND result='pending' AND reason='approved'
		AND host_id=? AND batch_id=? AND item_id=? AND session_id=? AND detail=? AND remote_path=? AND target_path=?`,
		r.OperationID, s.auditOwner, host.ID, r.TaskID, strconv.Itoa(r.Step), r.SessionID, string(detail), r.Path, r.BackupPath))
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return tx.Commit()
}

// ClaimRemediationCommand is the last single-use gate before SSH exec. The
// coordinator owns Begin and Finish for both command and SFTP operations.
func (s *Store) ClaimRemediationCommand(ctx context.Context, host Host, r RemediationAudit) error {
	if !r.valid() || host.KnownHostFP == "" || (r.Kind != "validate" && r.Kind != "reload" && r.Kind != "restart" && r.Kind != "status") {
		return ErrRemediationInvalid
	}
	return oneRemediation(s.execAudit(ctx, `UPDATE audit_logs SET reason='dispatched'
		WHERE operation_id=? AND operation_owner=? AND event_type='AI_REMEDIATION' AND result='pending' AND reason='approved'
		AND host_id=? AND batch_id=? AND item_id=? AND session_id=? AND json_extract(detail,'$.target')=?
		AND json_extract(detail,'$.kind')=? AND json_extract(detail,'$.version')=?
		AND COALESCE(json_extract(detail,'$.service'),'')=? AND COALESCE(json_extract(detail,'$.config_path'),'')=?`,
		r.OperationID, s.auditOwner, host.ID, r.TaskID, strconv.Itoa(r.Step), r.SessionID, remediationTarget(host), r.Kind, r.Version, r.Service, r.ConfigPath))
}

func (s *Store) RecordRemediationOverride(ctx context.Context, host Host, r RemediationAudit, rules []string) error {
	if !r.valid() || host.ID <= 0 || len(rules) == 0 {
		return ErrRemediationInvalid
	}
	for _, rule := range rules {
		if !diagnosticID.MatchString(rule) {
			return ErrRemediationInvalid
		}
	}
	return s.recordGuardOverride(ctx, host.ID, host.Name, r.SessionID, r.OperationID+":guard", "desktop-local", "", rules, r.TaskID, strconv.Itoa(r.Step), r.OperationID)
}

func (s *Store) FinishRemediation(ctx context.Context, operationID, status string) error {
	switch status {
	case "success", "failed", "blocked", "invalid", "expired", "timeout", "unavailable", "cancelled", "unknown", "unverified", "skipped":
	default:
		return ErrRemediationInvalid
	}
	return oneRemediation(s.execAudit(ctx, `UPDATE audit_logs SET result=?,severity=CASE WHEN ?='success' THEN 'INFO' ELSE 'WARN' END,
		detail=json_set(detail,'$.finished_at',CURRENT_TIMESTAMP) WHERE operation_id=? AND operation_owner=?
		AND event_type='AI_REMEDIATION' AND result='pending'`, status, status, operationID, s.auditOwner))
}

// ResolveRemediation is only used after a new, explicitly approved read of
// the affected file and backup. A service being active cannot prove a reload.
func (s *Store) ResolveRemediation(ctx context.Context, host Host, operationID, outcome string) error {
	if outcome != "success" && outcome != "failed" {
		return ErrRemediationInvalid
	}
	tx, err := s.beginImmediateTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := currentRemediationHost(ctx, tx, host)
	if err != nil {
		return err
	}
	err = oneRemediation(tx.ExecContext(ctx, `UPDATE audit_logs SET result=?,reason='reconciled',
		detail=json_set(detail,'$.prior_result',result,'$.reconciled_at',CURRENT_TIMESTAMP)
		WHERE operation_id=? AND host_id=? AND event_type='AI_REMEDIATION' AND result='unknown'
		AND json_extract(detail,'$.kind') IN ('save','rollback','cleanup') AND json_extract(detail,'$.target')=?`,
		outcome, operationID, host.ID, remediationTarget(*current)))
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListRemediations(ctx context.Context, hostID int64) ([]RemediationAudit, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	host, err := scanHost(tx.QueryRowContext(ctx, hostFullQuery+" WHERE h.id=?", hostID))
	if err != nil {
		return nil, err
	}
	if host.KnownHostFP == "" {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT operation_id,batch_id,item_id,session_id,remote_path,target_path,result,created_at,detail
		FROM audit_logs WHERE host_id=? AND event_type='AI_REMEDIATION' AND json_extract(detail,'$.target')=? ORDER BY id DESC`,
		host.ID, remediationTarget(*host))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []RemediationAudit
	for rows.Next() {
		r := RemediationAudit{HostID: host.ID}
		var step, detail string
		if err := rows.Scan(&r.OperationID, &r.TaskID, &step, &r.SessionID, &r.Path, &r.BackupPath, &r.Status, &r.StartedAt, &detail); err != nil {
			return nil, err
		}
		item := struct {
			*RemediationAudit
			Finished string `json:"finished_at"`
		}{RemediationAudit: &r}
		if json.Unmarshal([]byte(detail), &item) != nil || !r.valid() || step != strconv.Itoa(r.Step) {
			return nil, ErrRemediationInvalid
		}
		if item.Finished != "" {
			r.FinishedAt, err = time.Parse(time.DateTime, item.Finished)
			if err != nil {
				return nil, ErrRemediationInvalid
			}
		}
		records = append(records, r)
	}
	return records, rows.Err()
}
