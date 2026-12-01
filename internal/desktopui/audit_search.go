package desktopui

import (
	"context"
	"strings"
	"time"

	"ssh-guard/internal/store"
)

type auditSearchState struct {
	hostID                           int64
	event, keyword, from, until, err string
	applied                          store.AuditFilter
	current                          *store.AuditCursor
	previous                         []store.AuditCursor
	next                             *store.AuditCursor
}

func (a *App) loadAuditPage(cursor *store.AuditCursor) bool {
	page, err := a.store.ListAuditPage(context.Background(), a.auditSearch.applied, cursor)
	if err != nil {
		a.auditSearch.err = err.Error()
		return false
	}
	a.auditLogs = page.Entries
	a.auditSearch.current = cursor
	a.auditSearch.next = page.Next
	a.auditSearch.err = ""
	return true
}

func (a *App) applyAuditSearch() {
	s := &a.auditSearch
	filter := store.AuditFilter{HostID: s.hostID, Event: strings.TrimSpace(s.event), Keyword: strings.TrimSpace(s.keyword)}
	var err error
	if s.from != "" {
		filter.From, err = time.ParseInLocation("2006-01-02", s.from, time.Local)
		if err != nil {
			s.err = "起始日期格式应为 YYYY-MM-DD。"
			return
		}
	}
	if s.until != "" {
		filter.Until, err = time.ParseInLocation("2006-01-02", s.until, time.Local)
		if err != nil {
			s.err = "结束日期格式应为 YYYY-MM-DD。"
			return
		}
		filter.Until = filter.Until.AddDate(0, 0, 1)
	}
	if !filter.From.IsZero() && !filter.Until.IsZero() && !filter.From.Before(filter.Until) {
		s.err = "起始日期不能晚于结束日期。"
		return
	}
	previous := s.applied
	s.applied = filter
	if a.loadAuditPage(nil) {
		s.previous = nil
	} else {
		s.applied = previous
	}
}

func (a *App) nextAuditPage() {
	s := &a.auditSearch
	if s.next == nil {
		return
	}
	previous := store.AuditCursor{}
	if s.current != nil {
		previous = *s.current
	}
	next := *s.next
	if a.loadAuditPage(&next) {
		s.previous = append(s.previous, previous)
	}
}

func (a *App) previousAuditPage() {
	s := &a.auditSearch
	if len(s.previous) == 0 {
		return
	}
	previous := s.previous[len(s.previous)-1]
	var cursor *store.AuditCursor
	if previous.ID != 0 {
		cursor = &previous
	}
	if a.loadAuditPage(cursor) {
		s.previous = s.previous[:len(s.previous)-1]
	}
}
