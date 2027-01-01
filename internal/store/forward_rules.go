package store

type ForwardKind string

const (
	ForwardLocal   ForwardKind = "local"
	ForwardRemote  ForwardKind = "remote"
	ForwardDynamic ForwardKind = "dynamic"
)

type ForwardRule struct {
	ID        int64
	HostID    int64
	Kind      ForwardKind
	Listen    string
	Target    string
	AutoStart bool `json:"-"` // Device-local opt-in. Restoring a backup never starts a listener.
}

func (s *Store) ListForwardRules(hostID int64) ([]ForwardRule, error) {
	return s.listForwardRules("WHERE host_id = ?", hostID)
}

func (s *Store) AllForwardRules() ([]ForwardRule, error) {
	return s.listForwardRules("")
}

func (s *Store) listForwardRules(filter string, args ...any) ([]ForwardRule, error) {
	rows, err := s.db.Query("SELECT id, host_id, kind, listen_address, target_address, auto_start FROM forward_rules "+filter+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rules []ForwardRule
	for rows.Next() {
		var rule ForwardRule
		if err := rows.Scan(&rule.ID, &rule.HostID, &rule.Kind, &rule.Listen, &rule.Target, &rule.AutoStart); err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

func (s *Store) SetForwardAutoStart(rule ForwardRule, enable bool) error {
	result, err := s.db.Exec("UPDATE forward_rules SET auto_start = ? WHERE id = ? AND host_id = ? AND kind = ? AND listen_address = ? AND target_address = ?", enable, rule.ID, rule.HostID, rule.Kind, rule.Listen, rule.Target)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SaveForwardRule(rule ForwardRule) error {
	_, err := s.db.Exec("INSERT INTO forward_rules (host_id, kind, listen_address, target_address) VALUES (?, ?, ?, ?)",
		rule.HostID, rule.Kind, rule.Listen, rule.Target)
	return err
}

func (s *Store) DeleteForwardRule(hostID, ruleID int64) error {
	_, err := s.db.Exec("DELETE FROM forward_rules WHERE id = ? AND host_id = ?", ruleID, hostID)
	return err
}
