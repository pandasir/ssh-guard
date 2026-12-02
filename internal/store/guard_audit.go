package store

import (
	"context"
	"encoding/json"
	"fmt"
)

func (s *Store) RecordGuardOverride(ctx context.Context, hostID int64, hostName, sessionID, requestID, clientIP, command string, rules []string) error {
	detail, err := json.Marshal(struct {
		Command string   `json:"command"`
		Rules   []string `json:"rules"`
	}{Command: command, Rules: rules})
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO audit_logs (host_id,host_name,event_type,severity,client_ip,detail,operation_id,session_id,result) VALUES (?,?,?,?,?,?,?,?,?)`, hostID, hostName, "OVERRIDE_CMD", "WARN", clientIP, string(detail), requestID, sessionID, "confirmed")
	return err
}

func (s *Store) RecordGuardOverrideSendFailure(ctx context.Context, requestID string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE audit_logs SET result='send_failed' WHERE operation_id=? AND event_type='OVERRIDE_CMD'`, requestID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return fmt.Errorf("guard override audit missing: %s", requestID)
	}
	return nil
}
