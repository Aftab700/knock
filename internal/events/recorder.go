package events

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/Aftab700/knock/internal/db"
	"github.com/Aftab700/knock/internal/rules"
)

type Recorder struct {
	Store  *db.Store
	Rules  *rules.Engine
	Logger *slog.Logger
	// MaxConcurrent bounds storage and rule evaluation. Set before first use.
	// The zero value uses eight slots.
	MaxConcurrent int
	Adaptive      bool
	UnderPressure func() bool
	admission     captureAdmission
	dropped       atomic.Uint64
	lastWarning   atomic.Int64
}

var ErrBusy = errors.New("capture storage is busy")

// Reject excess capture work immediately rather than queueing goroutines and
// their payloads behind PostgreSQL connections during a flood or outage.
func (r *Recorder) acquire(ctx context.Context) (time.Time, error) {
	if err := ctx.Err(); err != nil {
		return time.Time{}, err
	}
	ceiling := r.MaxConcurrent
	if ceiling <= 0 {
		ceiling = initialCaptureLimit
	}
	var start time.Time
	if r.Adaptive {
		start = time.Now()
	}
	admitted, limit := r.admission.acquire(start, ceiling, r.UnderPressure)
	if admitted {
		return start, nil
	}
	count := r.dropped.Add(1)
	now := time.Now().UnixNano()
	last := r.lastWarning.Load()
	if now-last >= int64(time.Second) && r.lastWarning.CompareAndSwap(last, now) && r.Logger != nil {
		r.Logger.Warn("capture storage is busy; operations skipped", "capture_concurrency", limit, "total_skipped", count)
	}
	return time.Time{}, ErrBusy
}

func (r *Recorder) release(start time.Time, err error) {
	var elapsed time.Duration
	if !start.IsZero() {
		elapsed = time.Since(start)
	}
	r.admission.release(elapsed, err)
}

// LogError avoids emitting a log entry for every dropped capture in a flood.
// Recorder already emits a periodic overload warning with the skipped count.
func LogError(logger *slog.Logger, message string, err error, attributes ...any) {
	if !errors.Is(err, ErrBusy) {
		logger.Error(message, append(attributes, "error", err)...)
	}
}

func (r *Recorder) Save(ctx context.Context, event db.Event) error {
	_, err := r.Record(ctx, event)
	return err
}

func (r *Recorder) Record(ctx context.Context, event db.Event) (db.RecordResult, error) {
	start, err := r.acquire(ctx)
	if err != nil {
		return db.RecordResult{}, err
	}
	defer func() { r.release(start, err) }()
	id, err := r.Store.SaveWithID(ctx, event)
	if err != nil {
		return db.RecordResult{}, err
	}
	response, err := r.Rules.Evaluate(ctx, id, event)
	if err != nil {
		r.Logger.Error("evaluate event rules", "event_id", id, "error", err)
	}
	return db.RecordResult{ID: id, Response: response}, nil
}

func (r *Recorder) SaveResponse(ctx context.Context, id int64, raw string) error {
	start, err := r.acquire(ctx)
	if err != nil {
		return err
	}
	defer func() { r.release(start, err) }()
	err = r.Store.SaveResponse(ctx, id, raw)
	return err
}
