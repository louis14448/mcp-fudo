package tools

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Environment variables that set the optional limits of the MCP server.
const (
	EnvMaxCalls       = "MCP_FUDO_MAX_CALLS"
	EnvDeadline       = "MCP_FUDO_DEADLINE" // RFC 3339
	EnvMaxResultChars = "MCP_FUDO_MAX_RESULT_CHARS"
)

// Markers that start the error of a refused call, so that the caller can
// tell a reached limit from an ordinary error.
const (
	MarkerCalls    = "[MCP_FUDO_LIMIT:calls]"
	MarkerDeadline = "[MCP_FUDO_LIMIT:deadline]"
)

var (
	errCallLimit = errors.New(MarkerCalls + " The maximum number of data calls is reached. " +
		"Make no further data call. Write the report now with the data you have and set complete to false if data is missing.")
	errDeadline = errors.New(MarkerDeadline + " The time for data calls is over. " +
		"Make no further data call. Write the report now with the data you have and set complete to false if data is missing.")
)

// Limits bounds the tool calls of one server run. A zero field is no limit.
type Limits struct {
	MaxCalls       int
	Deadline       time.Time
	MaxResultChars int
}

// LimitsFromEnv reads the limits; an unset variable is no limit. An invalid
// value is an error, so that a run never goes on without its limit.
func LimitsFromEnv(getenv func(string) string) (Limits, error) {
	var l Limits
	for name, dst := range map[string]*int{EnvMaxCalls: &l.MaxCalls, EnvMaxResultChars: &l.MaxResultChars} {
		s := getenv(name)
		if s == "" {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			return Limits{}, fmt.Errorf("%s: %q is not a positive integer", name, s)
		}
		*dst = n
	}
	if s := getenv(EnvDeadline); s != "" {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return Limits{}, fmt.Errorf("%s: %w", EnvDeadline, err)
		}
		l.Deadline = t
	}
	return l, nil
}

// Limit wraps every handler with the limits. The call count is shared by all
// the tools. Past a limit, a handler returns the marker without running.
func Limit(defs []Definition, l Limits) []Definition {
	if l == (Limits{}) {
		return defs
	}
	var calls atomic.Int64
	out := make([]Definition, len(defs))
	for i, def := range defs {
		run := def.Handler
		def.Handler = func(ctx context.Context, params map[string]any) (string, error) {
			if !l.Deadline.IsZero() {
				if !time.Now().Before(l.Deadline) {
					return "", errDeadline
				}
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, l.Deadline)
				defer cancel()
			}
			if l.MaxCalls > 0 && calls.Add(1) > int64(l.MaxCalls) {
				return "", errCallLimit
			}
			result, err := run(ctx, params)
			// A cancelled handler can also return a result with missing parts.
			if !l.Deadline.IsZero() && !time.Now().Before(l.Deadline) && ctx.Err() != nil {
				return "", errDeadline
			}
			if size := utf8.RuneCountInString(result); err == nil && l.MaxResultChars > 0 && size > l.MaxResultChars {
				return "", fmt.Errorf("result too large (%d characters, limit %d): ask for a shorter period or use group_by", size, l.MaxResultChars)
			}
			return result, err
		}
		out[i] = def
	}
	return out
}
