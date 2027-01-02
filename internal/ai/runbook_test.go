package ai

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestRunbookFromReviewedTask(t *testing.T) {
	task := MemoryCandidate("private-service", []MemoryCheck{
		{Name: "log", Status: "success", Facts: map[string]int64{"http_502": 1}},
		{Name: "service", Status: "success", Facts: map[string]int64{"listen_port": 8102}},
		{Name: "config", Status: "success", Facts: map[string]int64{"config_port": 8002}},
		{Name: "service", Status: "failed"},
	}, []MemoryAction{{Kind: "save", Status: "success"}, {Kind: "verify", Status: "failed"}})
	task.MemoryMeta = confirmedMeta("task", "project", 20)
	task.Note = "historical notes"
	book := NewRunbook(task)
	if book.ID != task.ID || book.Policy != task.Policy || book.Name != "HTTP 502" || len(book.Steps) != 3 || book.Steps[2].Check != "config" || book.Validate() != nil {
		t.Fatalf("invalid draft: %+v", book)
	}
	book.Route[0] = 9
	if task.Route[0] == 9 {
		t.Fatal("editing the draft modified the source")
	}
	data, err := json.Marshal(book)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"8102", "8002", "private-service", "historical notes", "save", "failed"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("replayed previous detail: %s", secret)
		}
	}
}

func TestRunbookValidationAndUnresolvedDirectory(t *testing.T) {
	book := Runbook{MemoryMeta: confirmedMeta("book", "orders", 100), Name: "Storage", DirectoryID: "approved-path", Steps: []RunbookStep{
		{Check: "filesystem"}, {Check: "directory", After: 1, Condition: "disk_percent", Threshold: 85, Stop: true},
	}}
	m := HostMemory{Runbooks: []Runbook{book}}
	if err := m.Validate(); err != nil {
		t.Fatalf("deleting a referenced directory prevented review: %v", err)
	}
	for _, step := range []RunbookStep{
		{Check: "ssh other-host"}, {Check: "custom"}, {Check: "filesystem"}, {Check: "directory", After: 2, Condition: "success"},
		{Check: "directory", After: 3, Condition: "success"}, {Check: "directory", After: 1, Condition: "http_502", Threshold: 1},
		{Check: "directory", After: 1, Condition: "always"}, {Check: "directory", After: 1, Condition: "disk_percent", Threshold: 101},
		{Check: "directory", After: 1, Condition: "disk_percent", Threshold: -1}, {Check: "directory", Condition: "success"},
	} {
		edited := book
		edited.Steps = slices.Clone(book.Steps)
		edited.Steps[1] = step
		var failure *RunbookError
		if err := edited.Validate(); !errors.Is(err, ErrRunbook) || !errors.As(err, &failure) || failure.Step != 2 {
			t.Errorf("unexpected validation for %+v: %v", step, err)
		}
	}
	for _, edit := range []func(*Runbook){
		func(b *Runbook) { b.Name = "" }, func(b *Runbook) { b.DirectoryID = "/srv/old" }, func(b *Runbook) { b.Intent = "systemctl restart api" },
		func(b *Runbook) { b.Verification = "curl -I https://example.org" }, func(b *Runbook) { b.AppliesTo = "token: example" },
		func(b *Runbook) { b.Steps = nil }, func(b *Runbook) { b.Steps = make([]RunbookStep, 9) },
	} {
		edited := book
		edit(&edited)
		if _, err := edited.Next(nil); err == nil {
			t.Fatalf("executed invalid draft: %+v", edited)
		}
	}
	if err := book.Validate(); err != nil {
		t.Fatalf("failed edit invalidated original: %v", err)
	}
}

func TestRunbookUsesOnlyEarlierCurrentResults(t *testing.T) {
	book := Runbook{Name: "Review the API", Steps: []RunbookStep{
		{Check: "log"},
		{Check: "config", After: 1, Condition: "http_502", Threshold: 1, Stop: true},
		{Check: "service", After: 2, Condition: "success"},
		{Check: "resources"},
	}}
	errorsSeen := MemoryCheck{Name: "log", Status: "success", Facts: map[string]int64{"http_502": 1}}
	clean := MemoryCheck{Name: "log", Status: "success", Facts: map[string]int64{"http_502": 0}}
	config := MemoryCheck{Name: "config", Status: "success", Facts: map[string]int64{"config_port": 8102}}
	for _, tc := range []struct {
		done []MemoryCheck
		next string
		err  error
		step int
	}{
		{nil, "log", nil, 0},
		{[]MemoryCheck{errorsSeen}, "config", nil, 0},
		{[]MemoryCheck{errorsSeen, config}, "service", nil, 0},
		{[]MemoryCheck{clean}, "resources", nil, 0},
		{[]MemoryCheck{clean, {Name: "resources", Status: "success"}}, "", nil, 0},
		{[]MemoryCheck{{Name: "log", Status: "success"}}, "", ErrRunbookEvidence, 1},
		{[]MemoryCheck{{Name: "log", Status: "failed"}}, "", ErrRunbookEvidence, 1},
		{[]MemoryCheck{{Name: "log", Status: "success", Facts: map[string]int64{"partial": 1, "http_502": 1}}}, "", ErrRunbookEvidence, 1},
		{[]MemoryCheck{config}, "", ErrRunbookEvidence, 1},
		{[]MemoryCheck{errorsSeen, {Name: "config", Status: "unknown"}}, "", ErrRunbookStopped, 2},
		{[]MemoryCheck{clean, config}, "", ErrRunbookEvidence, 4},
	} {
		next, err := book.Next(tc.done)
		var failure *RunbookError
		if next != tc.next || !errors.Is(err, tc.err) || tc.step > 0 && (!errors.As(err, &failure) || failure.Step != tc.step) {
			t.Errorf("%v: next=%q error=%v", tc.done, next, err)
		}
	}
}
