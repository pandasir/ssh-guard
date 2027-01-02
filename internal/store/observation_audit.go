package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
)

// Timed observations have their own sample numbering. Do not extend the
// eight-step catalogs used by existing diagnostic plans.
type ObservationAudit struct {
	TaskID, OperationID string `json:"-"`
	Check               string `json:"check"`
	Sample              int    `json:"sample"`
	Version             int    `json:"version"`
}

func (a ObservationAudit) Valid() bool {
	switch a.Check {
	case "resources", "service", "config", "http":
		return diagnosticID.MatchString(a.TaskID) && diagnosticID.MatchString(a.OperationID) && a.Version > 0 && a.Sample >= 1 && a.Sample <= 512
	default:
		return false
	}
}

func (s *Store) BeginObservation(ctx context.Context, host Host, a ObservationAudit, sessionID string, confirm bool) error {
	decision := "authorized"
	if confirm {
		decision = "confirmed"
	}
	return s.recordObservation(ctx, host, a, sessionID, decision, "pending")
}

func (s *Store) RecordObservationSkip(ctx context.Context, host Host, taskID, operationID, check string, sample, version int, status string) error {
	switch status {
	case "blocked", "failed", "unavailable", "unauthorized", "skipped", "missing", "expired", "cancelled", "invalid", "budget", "timeout", "paused", "missed", "stopped":
		a := ObservationAudit{TaskID: taskID, OperationID: operationID, Check: check, Sample: sample, Version: version}
		return s.recordObservation(ctx, host, a, "", "not_executed", status)
	default:
		return errors.New("invalid observation decision")
	}
}

func (s *Store) recordObservation(ctx context.Context, host Host, a ObservationAudit, sessionID, decision, status string) error {
	if host.ID <= 0 || !a.Valid() || sessionID != "" && !diagnosticID.MatchString(sessionID) {
		return errors.New("invalid observation identity")
	}
	detail, err := json.Marshal(struct {
		ObservationAudit
		Mode string `json:"mode"`
	}{a, "observation"})
	if err != nil {
		return err
	}
	severity := "INFO"
	if status != "pending" && status != "skipped" && status != "paused" {
		severity = "WARN"
	}
	// Claim the scheduled point in the same statement as its durable intent.
	// A newly generated operation ID cannot replay an earlier point or skip.
	item := strconv.Itoa(a.Sample)
	result, err := s.execAudit(ctx, `INSERT INTO audit_logs
		(host_id,host_name,event_type,severity,client_ip,detail,operation_id,session_id,batch_id,item_id,result,reason,operation_owner)
		SELECT ?,?,'AI_DIAGNOSTIC',?,'desktop-local',?,?,?,?,?,?,?,?
		WHERE NOT EXISTS (SELECT 1 FROM audit_logs WHERE host_id=? AND event_type='AI_DIAGNOSTIC' AND batch_id=? AND item_id=?
			AND json_extract(detail,'$.mode')='observation' AND json_extract(detail,'$.version')=? AND json_extract(detail,'$.check')=?)`,
		host.ID, host.Name, severity, string(detail), a.OperationID, sessionID, a.TaskID, item, status, decision, s.auditOwner, host.ID, a.TaskID, item, a.Version, a.Check)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return errors.New("observation point already claimed")
	}
	return err
}

func (s *Store) RecordObservationOverride(ctx context.Context, host Host, a ObservationAudit, sessionID string, rules []string) error {
	if !a.Valid() || host.ID <= 0 || !diagnosticID.MatchString(sessionID) || len(rules) == 0 {
		return errors.New("invalid observation override")
	}
	for _, rule := range rules {
		if !diagnosticID.MatchString(rule) {
			return errors.New("invalid rule identifier")
		}
	}
	return s.recordGuardOverride(ctx, host.ID, host.Name, sessionID, a.OperationID+":guard", "desktop-local", "", rules, a.TaskID, strconv.Itoa(a.Sample), a.OperationID)
}

// A background dial has no session ID until the verified handshake finishes.
// Keep its original intent in place through the dial and bind it exactly once.
func (s *Store) BindObservationSession(ctx context.Context, a ObservationAudit, sessionID string) error {
	if !a.Valid() || !diagnosticID.MatchString(sessionID) {
		return errors.New("invalid observation session")
	}
	result, err := s.execAudit(ctx, `UPDATE audit_logs SET session_id=? WHERE operation_id=? AND operation_owner=? AND batch_id=? AND item_id=?
		AND event_type='AI_DIAGNOSTIC' AND result='pending' AND session_id='' AND json_extract(detail,'$.mode')='observation'
		AND json_extract(detail,'$.version')=? AND json_extract(detail,'$.check')=?`, sessionID, a.OperationID, s.auditOwner, a.TaskID, strconv.Itoa(a.Sample), a.Version, a.Check)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return errors.New("observation session mismatch")
	}
	return err
}
