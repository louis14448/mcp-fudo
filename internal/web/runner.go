package web

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/engine"
	"github.com/louisbiancherin/mcp-fudo/internal/report"
)

// Limits are the caps of one question.
type Limits struct {
	MaxUSD   float64
	MaxCalls int
	MaxTime  time.Duration
}

// Phases of the app.
const (
	phaseIdle     = "idle"
	phaseRunning  = "running"  // the model works, Stop is possible
	phaseStopping = "stopping" // Stop was pressed
	phaseSaving   = "saving"   // the files are being written
)

// Outcomes of the last question.
const (
	outcomeComplete = "complete"
	outcomePartial  = "partial"
	outcomeFailed   = "failed"
	outcomeStopped  = "stopped"
)

// state is what the page shows. It is sent whole at each change.
type state struct {
	Phase     string        `json:"phase"`
	Question  string        `json:"question"`
	Model     string        `json:"model"`
	ElapsedMS int64         `json:"elapsed_ms"`
	Calls     int           `json:"calls"`
	MaxCalls  int           `json:"max_calls"`
	Steps     []step        `json:"steps"` // only grows during a run: copies of the state share it
	Outcome   string        `json:"outcome"`
	Message   string        `json:"message"`
	CostUSD   *float64      `json:"cost_usd"` // null when unknown
	Report    *report.Entry `json:"report"`
}

var (
	errBusy  = errors.New("une question est déjà en cours")
	errEnded = errors.New("l'application s'arrête")
)

// runner answers one question at a time and tells its subscribers.
type runner struct {
	engine engine.Engine
	store  *report.Store
	limits Limits

	mu      sync.Mutex
	state   state
	started time.Time
	stop    context.CancelFunc // of the running question
	closed  bool
	subs    map[chan state]struct{}
	wg      sync.WaitGroup

	life    context.Context // ends with the app
	endLife context.CancelFunc
}

func newRunner(e engine.Engine, store *report.Store, limits Limits) *runner {
	r := &runner{engine: e, store: store, limits: limits, state: state{Phase: phaseIdle, Steps: []step{}}, subs: map[chan state]struct{}{}}
	r.life, r.endLife = context.WithCancel(context.Background())
	return r
}

// start begins a question. The error text is in French.
func (r *runner) start(question, model string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errEnded
	}
	if r.state.Phase != phaseIdle {
		return errBusy
	}
	if err := r.engine.Check(); err != nil {
		return err
	}
	if err := r.store.Prepare(); err != nil {
		slog.Error("reports folder", "error", err)
		return errors.New("le dossier des rapports n'est pas accessible en écriture, vérifie web.reports_dir dans config.yml")
	}
	ctx, cancel := context.WithCancel(r.life)
	r.stop = cancel
	r.started = time.Now()
	r.state = state{Phase: phaseRunning, Question: question, Model: model, MaxCalls: r.limits.MaxCalls, Steps: []step{}}
	r.publish()
	r.wg.Go(func() {
		defer cancel()
		defer func() { // a defect in one report must not end the app
			if p := recover(); p != nil {
				slog.Error("question crashed", "panic", p, "stack", string(debug.Stack()))
				r.finish(outcomeFailed, "Une erreur interne a empêché la création du rapport. Le détail est dans le terminal.", nil, nil)
			}
		}()
		r.run(ctx, question, model)
	})
	return nil
}

func (r *runner) run(ctx context.Context, question, model string) {
	res := r.engine.Run(ctx, engine.Request{
		Question: question, Model: model,
		MaxUSD: r.limits.MaxUSD, MaxCalls: r.limits.MaxCalls, MaxTime: r.limits.MaxTime,
	}, func(c engine.Call) {
		r.update(func(s *state) { s.Steps, s.Calls = append(s.Steps, newStep(c, time.Since(r.started))), c.Number })
	})
	slog.Info("question ended", "status", res.Status, "model", res.ModelID, "calls", len(res.Calls),
		"cost_estimate_usd", costText(res.CostUSD), "duration", res.EndedAt.Sub(res.StartedAt).Round(time.Second).String())

	switch saving := r.beginSaving(res.Status); {
	case saving:
	case res.Status != engine.Failed || r.stopping():
		r.finish(outcomeStopped, "Question arrêtée. Aucun rapport n'a été créé.", res.CostUSD, nil)
		return
	default:
		r.finish(outcomeFailed, res.Reason, res.CostUSD, nil)
		return
	}
	t := trace(r.engine.Name(), question, model, res)
	entry, err := r.store.Save(r.life, t, res.Content)
	if err != nil {
		slog.Error("save report", "error", err)
		r.finish(outcomeFailed, "Le rapport n'a pas pu être enregistré. Vérifie le dossier des rapports.", res.CostUSD, nil)
		return
	}
	r.finish(t.Status, res.Reason, res.CostUSD, &entry)
}

// beginSaving moves to the saving phase when there is a report to save and
// Stop was not pressed in the meantime.
func (r *runner) beginSaving(status engine.Status) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.Phase != phaseRunning || (status != engine.Complete && status != engine.Partial) {
		return false
	}
	r.state.Phase = phaseSaving
	r.publish()
	return true
}

func (r *runner) stopping() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.Phase == phaseStopping
}

func costText(cost *float64) string {
	if cost == nil {
		return "unknown"
	}
	return strconv.FormatFloat(*cost, 'f', 4, 64)
}

func trace(engineName, question, model string, res engine.Result) report.Trace {
	t := report.Trace{
		Title: "Rapport partiel sans données", Question: question, Engine: engineName, Model: model, ModelID: res.ModelID,
		StartedAt: res.StartedAt, EndedAt: res.EndedAt, Status: report.StatusComplete,
		CostUSD: res.CostUSD, ToolCalls: res.Calls, Content: res.Raw,
	}
	if res.Status == engine.Partial {
		t.Status, t.PartialReason = report.StatusPartial, res.Reason
	}
	if res.Content != nil {
		t.Title = res.Content.Title
	}
	return t
}

func (r *runner) finish(outcome, message string, cost *float64, entry *report.Entry) {
	r.update(func(s *state) {
		s.ElapsedMS = time.Since(r.started).Milliseconds()
		s.Phase, s.Outcome, s.Message, s.CostUSD, s.Report = phaseIdle, outcome, message, cost, entry
	})
}

// cancel is the Stop button. It has no effect while files are written.
func (r *runner) cancel() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.Phase == phaseRunning {
		r.state.Phase = phaseStopping
		r.stop()
		r.publish()
	}
}

// close stops the running question and waits for its end.
func (r *runner) close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.endLife()
	r.wg.Wait()
}

func (r *runner) update(change func(*state)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	change(&r.state)
	r.publish()
}

// current returns the state with its elapsed time. r.mu is held.
func (r *runner) current() state {
	s := r.state
	if s.Phase != phaseIdle {
		s.ElapsedMS = time.Since(r.started).Milliseconds()
	}
	return s
}

// publish sends the state to every subscriber. A slow subscriber only
// misses older states. r.mu is held.
func (r *runner) publish() {
	s := r.current()
	for ch := range r.subs {
		select {
		case <-ch:
		default:
		}
		ch <- s // the buffer has room: only publish sends
	}
}

// subscribe returns a channel that starts with the current state.
func (r *runner) subscribe() (ch chan state, unsubscribe func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ch = make(chan state, 1)
	ch <- r.current()
	r.subs[ch] = struct{}{}
	return ch, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.subs, ch)
	}
}
