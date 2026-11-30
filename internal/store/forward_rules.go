package store

type ForwardKind string

const (
	ForwardLocal   ForwardKind = "local"
	ForwardRemote  ForwardKind = "remote"
	ForwardDynamic ForwardKind = "dynamic"
)

type ForwardRule struct {
	ID     int64
	HostID int64
	Kind   ForwardKind
	Listen string
	Target string
}

func (s *Store) ListForwardRules(hostID int64) ([]ForwardRule, error) {
	rows, err := s.db.Query("SELECT id, kind, listen_address, target_address FROM forward_rules WHERE host_id = ? ORDER BY id", hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rules []ForwardRule
	for rows.Next() {
		rule := ForwardRule{HostID: hostID}
		if err := rows.Scan(&rule.ID, &rule.Kind, &rule.Listen, &rule.Target); err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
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
