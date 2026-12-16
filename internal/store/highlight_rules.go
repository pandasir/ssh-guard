package store

import (
	"database/sql"
	"fmt"
	"strings"

	"ssh-guard/internal/termhighlight"
)

// TagHighlightScheme binds a host tag to a concrete highlight scheme.
type TagHighlightScheme struct {
	TagID    int64  `json:"tag_id"`
	TagName  string `json:"tag_name,omitempty"`
	SchemeID string `json:"scheme_id"`
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) ListHighlightRules() ([]termhighlight.CustomRule, error) {
	rows, err := s.db.Query(`
		SELECT id, name, pattern, match_mode, ignore_case, scheme_scope, color_slot,
		       bold, italic, underline, dim, override_fg, priority, enabled
		FROM highlight_rules
		ORDER BY priority DESC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []termhighlight.CustomRule
	for rows.Next() {
		var r termhighlight.CustomRule
		var ignoreCase, bold, italic, underline, dim, overrideFG, enabled int
		if err := rows.Scan(
			&r.ID, &r.Name, &r.Pattern, &r.MatchMode, &ignoreCase, &r.SchemeScope, &r.ColorSlot,
			&bold, &italic, &underline, &dim, &overrideFG, &r.Priority, &enabled,
		); err != nil {
			return nil, err
		}
		r.IgnoreCase = ignoreCase != 0
		r.Bold = bold != 0
		r.Italic = italic != 0
		r.Underline = underline != 0
		r.Dim = dim != 0
		r.OverrideFG = overrideFG != 0
		r.Enabled = enabled != 0
		out = append(out, r)
	}
	if out == nil {
		out = []termhighlight.CustomRule{}
	}
	return out, rows.Err()
}

func (s *Store) CreateHighlightRule(r termhighlight.CustomRule) (int64, error) {
	r = termhighlight.NormalizeCustomRule(r)
	if err := termhighlight.ValidateCustomRule(r); err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`
		INSERT INTO highlight_rules (
			name, pattern, match_mode, ignore_case, scheme_scope, color_slot,
			bold, italic, underline, dim, override_fg, priority, enabled
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.Name, r.Pattern, r.MatchMode, boolToInt(r.IgnoreCase), r.SchemeScope, r.ColorSlot,
		boolToInt(r.Bold), boolToInt(r.Italic), boolToInt(r.Underline), boolToInt(r.Dim), boolToInt(r.OverrideFG),
		r.Priority, boolToInt(r.Enabled))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateHighlightRule(r termhighlight.CustomRule) error {
	if r.ID <= 0 {
		return ErrNotFound
	}
	r = termhighlight.NormalizeCustomRule(r)
	if err := termhighlight.ValidateCustomRule(r); err != nil {
		return err
	}
	res, err := s.db.Exec(`
		UPDATE highlight_rules
		SET name = ?, pattern = ?, match_mode = ?, ignore_case = ?, scheme_scope = ?, color_slot = ?,
		    bold = ?, italic = ?, underline = ?, dim = ?, override_fg = ?, priority = ?, enabled = ?
		WHERE id = ?
	`, r.Name, r.Pattern, r.MatchMode, boolToInt(r.IgnoreCase), r.SchemeScope, r.ColorSlot,
		boolToInt(r.Bold), boolToInt(r.Italic), boolToInt(r.Underline), boolToInt(r.Dim), boolToInt(r.OverrideFG),
		r.Priority, boolToInt(r.Enabled), r.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteHighlightRule(id int64) error {
	res, err := s.db.Exec(`DELETE FROM highlight_rules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ReplaceHighlightRules(rules []termhighlight.CustomRule) error {
	clean := make([]termhighlight.CustomRule, 0, len(rules))
	for _, r := range rules {
		r = termhighlight.NormalizeCustomRule(r)
		if err := termhighlight.ValidateCustomRule(r); err != nil {
			return err
		}
		clean = append(clean, r)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM highlight_rules`); err != nil {
		return err
	}
	for _, r := range clean {
		if _, err := tx.Exec(`
			INSERT INTO highlight_rules (
				name, pattern, match_mode, ignore_case, scheme_scope, color_slot,
				bold, italic, underline, dim, override_fg, priority, enabled
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, r.Name, r.Pattern, r.MatchMode, boolToInt(r.IgnoreCase), r.SchemeScope, r.ColorSlot,
			boolToInt(r.Bold), boolToInt(r.Italic), boolToInt(r.Underline), boolToInt(r.Dim), boolToInt(r.OverrideFG),
			r.Priority, boolToInt(r.Enabled)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListTagHighlightSchemes() ([]TagHighlightScheme, error) {
	rows, err := s.db.Query(`
		SELECT th.tag_id, t.name, th.scheme_id
		FROM tag_highlight_schemes th
		JOIN tags t ON t.id = th.tag_id
		ORDER BY LOWER(t.name) ASC, th.tag_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TagHighlightScheme
	for rows.Next() {
		var item TagHighlightScheme
		if err := rows.Scan(&item.TagID, &item.TagName, &item.SchemeID); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if out == nil {
		out = []TagHighlightScheme{}
	}
	return out, rows.Err()
}

func (s *Store) TagHighlightSchemeMap() (map[string]string, error) {
	items, err := s.ListTagHighlightSchemes()
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(items))
	for _, item := range items {
		key := strings.ToLower(strings.TrimSpace(item.TagName))
		if key != "" && termhighlight.IsValidScheme(item.SchemeID) {
			out[key] = item.SchemeID
		}
	}
	return out, nil
}

func (s *Store) SetTagHighlightScheme(tagID int64, schemeID string) error {
	if tagID <= 0 {
		return fmt.Errorf("无效标签 ID")
	}
	norm := termhighlight.NormalizeBindingScheme(schemeID)
	if norm == termhighlight.SchemeInherit {
		_, err := s.db.Exec(`DELETE FROM tag_highlight_schemes WHERE tag_id = ?`, tagID)
		return err
	}
	_, err := s.db.Exec(`
		INSERT INTO tag_highlight_schemes (tag_id, scheme_id) VALUES (?, ?)
		ON CONFLICT(tag_id) DO UPDATE SET scheme_id = excluded.scheme_id
	`, tagID, norm)
	return err
}

func scanHighlightRule(row interface{ Scan(...any) error }) (termhighlight.CustomRule, error) {
	var r termhighlight.CustomRule
	var ignoreCase, bold, italic, underline, dim, overrideFG, enabled int
	err := row.Scan(
		&r.ID, &r.Name, &r.Pattern, &r.MatchMode, &ignoreCase, &r.SchemeScope, &r.ColorSlot,
		&bold, &italic, &underline, &dim, &overrideFG, &r.Priority, &enabled,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return r, ErrNotFound
		}
		return r, err
	}
	r.IgnoreCase = ignoreCase != 0
	r.Bold = bold != 0
	r.Italic = italic != 0
	r.Underline = underline != 0
	r.Dim = dim != 0
	r.OverrideFG = overrideFG != 0
	r.Enabled = enabled != 0
	return r, nil
}
