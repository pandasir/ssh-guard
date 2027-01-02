package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
)

// Only structured, validated metadata may reach the diagnostic audit trail.
type DiagnosticAudit struct {
	TaskID      string `json:"-"`
	OperationID string `json:"-"`
	Check       string `json:"check"`
	Step        int    `json:"step"`
	Attempt     int    `json:"attempt"`
	Version     int    `json:"version"`
}

var diagnosticID = regexp.MustCompile("^[A-Za-z0-9_.:-]{1,128}$")

func (d DiagnosticAudit) Valid() bool {
	return d.mode() != "" && diagnosticID.MatchString(d.TaskID) && diagnosticID.MatchString(d.OperationID) &&
		d.Step >= 1 && d.Step <= 8 && d.Attempt > 0 && d.Version > 0
}

// Catalog names are disjoint. Derive the mode locally so neither the agent
// nor a remote error can add arbitrary metadata to an audit record.
func (d DiagnosticAudit) mode() string {
	switch d.Check {
	case "disk", "inode", "kernel":
		return "fleet"
	case "resources", "processes", "service", "container", "filesystem", "directory", "log", "config":
		return "diagnose"
	default:
		return ""
	}
}

func (s *Store) RecordDiagnosticSkip(ctx context.Context, host Host, taskID, operationID, check string, step, attempt, version int, status string) error {
	d := DiagnosticAudit{taskID, operationID, check, step, attempt, version}
	switch status {
	case "blocked", "failed", "unavailable", "unauthorized", "skipped", "missing", "expired", "cancelled", "invalid", "budget", "timeout":
		return s.recordDiagnostic(ctx, host, d, "", "not_executed", status)
	}
	return errors.New("invalid diagnostic decision")
}

func (s *Store) BeginDiagnostic(ctx context.Context, host Host, d DiagnosticAudit, sessionID string, confirm bool) error {
	decision := "authorized"
	if confirm {
		decision = "confirmed"
	}
	return s.recordDiagnostic(ctx, host, d, sessionID, decision, "pending")
}

func (s *Store) recordDiagnostic(ctx context.Context, host Host, d DiagnosticAudit, sessionID, decision, status string) error {
	if host.ID <= 0 || !d.Valid() || sessionID != "" && !diagnosticID.MatchString(sessionID) {
		return errors.New("invalid diagnostic identity")
	}
	detail, err := json.Marshal(struct {
		DiagnosticAudit
		Mode string `json:"mode"`
	}{d, d.mode()})
	if err != nil {
		return err
	}
	severity := "INFO"
	if status != "pending" && status != "skipped" {
		severity = "WARN"
	}
	_, err = s.execAudit(ctx, `INSERT INTO audit_logs
		(host_id,host_name,event_type,severity,client_ip,detail,operation_id,session_id,batch_id,item_id,result,reason,operation_owner)
		VALUES(?,?,'AI_DIAGNOSTIC',?,'desktop-local',?,?,?,?,?,?,?,?)`,
		host.ID, host.Name, severity, string(detail), d.OperationID, sessionID, d.TaskID, strconv.Itoa(d.Step), status, decision, s.auditOwner)
	return err
}

// The operation ID is unique. A duplicate callback cannot replace a terminal
// outcome. Recovery marks interrupted pending rows as unknown on next open.
func (s *Store) FinishDiagnostic(ctx context.Context, operationID, status string, truncated bool) error {
	switch status {
	case "success", "failed", "blocked", "expired", "invalid", "timeout", "unknown", "cancelled", "unavailable":
	default:
		return errors.New("invalid diagnostic outcome")
	}
	severity := "INFO"
	if status != "success" || truncated {
		severity = "WARN"
	}
	result, err := s.execAudit(ctx, `UPDATE audit_logs SET result=?,severity=?,
		detail=json_set(detail,'$.truncated',json(?),'$.finished_at',CURRENT_TIMESTAMP)
		WHERE operation_id=? AND operation_owner=? AND event_type='AI_DIAGNOSTIC' AND result='pending'`,
		status, severity, strconv.FormatBool(truncated), operationID, s.auditOwner)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return sql.ErrNoRows
	}
	return err
}

func (s *Store) RecordDiagnosticOverride(ctx context.Context, host Host, d DiagnosticAudit, sessionID string, rules []string) error {
	if !d.Valid() || host.ID <= 0 || !diagnosticID.MatchString(sessionID) || len(rules) == 0 {
		return errors.New("invalid diagnostic override")
	}
	for _, rule := range rules {
		if !diagnosticID.MatchString(rule) {
			return errors.New("invalid rule identifier")
		}
	}
	return s.recordGuardOverride(ctx, host.ID, host.Name, sessionID, d.OperationID+":guard", "desktop-local", "", rules, d.TaskID, strconv.Itoa(d.Step), d.OperationID)
}
