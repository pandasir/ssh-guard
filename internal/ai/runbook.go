package ai

import (
	"errors"
	"fmt"
	"slices"

	"ssh-guard/internal/sshproxy"
)

// Only Steps can select tools. Text fields are review notes. All live
// arguments must be supplied or resolved again on the current connection.
type Runbook struct {
	MemoryMeta
	Name, AppliesTo, DirectoryID, Intent, Verification string
	Steps                                              []RunbookStep
}

type RunbookStep struct {
	Check     string
	After     int // one-based earlier step, zero for an unconditional check
	Condition string
	Threshold int64
	Stop      bool // stop if this check fails or its result is incomplete
}

var (
	ErrRunbook         = errors.New("invalid runbook")
	ErrRunbookEvidence = errors.New("required current evidence is missing")
	ErrRunbookStopped  = errors.New("runbook stop condition met")
)

type RunbookError struct {
	Step int
	Err  error
}

func (e *RunbookError) Error() string { return fmt.Sprintf("step %d: %v", e.Step, e.Err) }
func (e *RunbookError) Unwrap() error { return e.Err }

// NewRunbook copies the observed order only. Service names, measurements,
// concrete paths and all decisions are resolved again by the next task.
func NewRunbook(t MemoryTask) Runbook {
	book := Runbook{MemoryMeta: t.MemoryMeta, Name: t.Symptom}
	book.Route = slices.Clone(t.Route)
	book.Groups = slices.Clone(t.Groups)
	seen := make(map[string]bool)
	for _, check := range t.Checks {
		if !check.valid() || seen[check.Name] {
			continue
		}
		seen[check.Name] = true
		book.Steps = append(book.Steps, RunbookStep{Check: check.Name, Condition: "always", Stop: true})
	}
	return book
}

// Validation also applies to unsaved drafts. HostMemory.Validate separately
// checks the provenance metadata assigned at confirmation.
func (r Runbook) Validate() error {
	if r.Name == "" || len(r.Steps) == 0 || len(r.Steps) > 8 || r.DirectoryID != "" && !agentIDPattern.MatchString(r.DirectoryID) {
		return ErrRunbook
	}
	if err := memoryText(r.Name, 160); err != nil {
		return err
	}
	for _, note := range []string{r.AppliesTo, r.Intent, r.Verification} {
		if err := memoryText(note, 256); err != nil {
			return err
		}
	}
	seen := make(map[string]bool)
	for i, step := range r.Steps {
		if len(sshproxy.AgentFieldNames(step.Check)) == 0 || seen[step.Check] || !step.validCondition(r.Steps[:i]) {
			return &RunbookError{Step: i + 1, Err: ErrRunbook}
		}
		seen[step.Check] = true
	}
	if r.DirectoryID != "" && !seen["filesystem"] && !seen["directory"] {
		return ErrRunbook
	}
	return nil
}

func (s RunbookStep) validCondition(prior []RunbookStep) bool {
	if s.After == 0 {
		return (s.Condition == "" || s.Condition == "always") && s.Threshold == 0
	}
	if s.After < 0 || s.After > len(prior) {
		return false
	}
	switch s.Condition {
	case "success":
		return s.Threshold == 0
	case "http_502", "disk_percent", "inode_percent", "cpu_percent", "memory_percent":
		return s.Threshold > 0 && sshproxy.AgentFactAllowed(prior[s.After-1].Check, s.Condition, s.Threshold)
	}
	return false
}

// Next consumes the ordered, current-task observations only. A false predicate
// skips the branch including its children. Missing evidence must never be
// treated as a measured zero or silently select the other branch.
func (r Runbook) Next(results []MemoryCheck) (string, error) {
	if err := r.Validate(); err != nil {
		return "", err
	}
	observed := make([]*MemoryCheck, len(r.Steps))
	for i, step := range r.Steps {
		if step.After > 0 {
			parent := observed[step.After-1]
			if parent == nil {
				continue
			}
			if parent.Status != "success" || parent.Facts["partial"] != 0 {
				return "", &RunbookError{Step: step.After, Err: ErrRunbookEvidence}
			}
			if step.Condition != "success" {
				value, ok := parent.Facts[step.Condition]
				if !ok {
					return "", &RunbookError{Step: step.After, Err: ErrRunbookEvidence}
				}
				if value < step.Threshold {
					continue
				}
			}
		}
		if len(results) == 0 {
			return step.Check, nil
		}
		c := &results[0]
		if c.Name != step.Check || !c.valid() {
			return "", &RunbookError{Step: i + 1, Err: ErrRunbookEvidence}
		}
		if step.Stop && (c.Status != "success" || c.Facts["partial"] != 0) {
			return "", &RunbookError{Step: i + 1, Err: ErrRunbookStopped}
		}
		observed[i] = c
		results = results[1:]
	}
	if len(results) != 0 {
		return "", ErrRunbookEvidence
	}
	return "", nil
}
