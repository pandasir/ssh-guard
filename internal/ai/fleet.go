package ai

import "time"

// FleetResult is one immutable attempt within a task. Host and ID are
// task-local aliases. Output stays local until a separate preview is approved.
type FleetResult struct {
	TaskID, ID, Host, Check, Status string
	Output                          string `json:"-"`
	Step, Attempt, Version          int
	SourceVersion                   int `json:"-"`
	At                              time.Time
	Truncated, AuditError           bool
}

type FleetStep struct {
	Purpose   string   `json:"purpose"`
	Hosts     []string `json:"hosts"`
	Check     string   `json:"check"`
	After     int      `json:"after"`
	Condition string   `json:"condition,omitempty"`
	Threshold int      `json:"threshold"`
}

type FleetPlan struct {
	Steps []FleetStep `json:"steps"`
}

// Each comparison covers one metric across the whole selected inventory.
// Rows point back to evidence IDs and one-based lines in the original output.
type FleetComparison struct {
	Check, Mount        string
	Total, Valid, Above int
	Rows                []FleetMetric
}

type FleetMetric struct {
	Host, ID, Reason, Value string
	Percent, Line           int
}
