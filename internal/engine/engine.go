// Package engine answers a question about the restaurant with a model that
// reads FUDO data through tools, and returns the structured report content.
package engine

import (
	"context"
	"encoding/json"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/report"
)

// Engine answers one question. Cancelling ctx is the Stop button.
type Engine interface {
	Name() string
	// Check reports what is missing on this computer, in French.
	Check() error
	// Run answers the question and calls onCall at each data call.
	Run(ctx context.Context, req Request, onCall func(Call)) Result
}

// Request is a question with its caps, which are all above zero.
type Request struct {
	Question string
	Model    string
	MaxUSD   float64
	MaxCalls int
	MaxTime  time.Duration
}

// Call is a data call that has just started.
type Call struct {
	Tool   string
	Args   string
	Number int // from 1
}

type Status int

const (
	Failed   Status = iota // nothing to save, Reason says why
	Complete               // full report
	Partial                // a cap was reached or data is missing, Reason says which
	Stopped                // ctx was cancelled
)

// Result is the outcome of a run. Content is nil unless the model answered:
// a partial result without content becomes a report without figures.
type Result struct {
	Status    Status
	Reason    string // in French
	Content   *report.Content
	Raw       json.RawMessage // Content as sent by the model
	ModelID   string
	CostUSD   *float64 // estimate at API prices, nil when the run was cut
	Calls     []report.ToolCall
	StartedAt time.Time
	EndedAt   time.Time
}
