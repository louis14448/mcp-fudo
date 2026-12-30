package report

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Statuses of a run that leaves files.
const (
	StatusComplete = "complete"
	StatusPartial  = "partial"
)

// ToolCall is one data call made by the model. The result is not kept: it is
// large and may hold customer details.
type ToolCall struct {
	Name       string         `json:"name"`
	Args       map[string]any `json:"arguments"`
	DurationMS int64          `json:"duration_ms"`
	Error      bool           `json:"error"`
	ErrorText  string         `json:"error_text,omitempty"` // such as "fudo: HTTP 403"
	// Interrupted is an error too: the run ended before the result came.
	Interrupted bool `json:"interrupted,omitempty"`
}

// Fail records why the call failed.
func (c *ToolCall) Fail(text string) {
	c.Error, c.ErrorText = true, cut(strings.TrimSpace(text), maxShort)
}

// ArgsText writes the arguments on one line, in a stable order.
func (c ToolCall) ArgsText() string {
	keys := make([]string, 0, len(c.Args))
	for k := range c.Args {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%v", k, c.Args[k])
	}
	return cut(strings.Join(parts, " "), maxShort)
}

// Trace is the JSON file kept beside a report.
type Trace struct {
	Title         string          `json:"title"`
	Question      string          `json:"question"`
	Engine        string          `json:"engine"`
	Model         string          `json:"model"`
	ModelID       string          `json:"model_id,omitempty"`
	StartedAt     time.Time       `json:"started_at"`
	EndedAt       time.Time       `json:"ended_at"`
	Status        string          `json:"status"`
	PartialReason string          `json:"partial_reason,omitempty"`
	CostUSD       *float64        `json:"cost_estimate_usd"` // null when the run was cut
	ToolCalls     []ToolCall      `json:"tool_calls"`
	Content       json.RawMessage `json:"content"` // null for a report without an answer
	PDF           PDFStatus       `json:"pdf"`
}

type PDFStatus struct {
	Created bool   `json:"created"`
	Error   string `json:"error,omitempty"`
}
