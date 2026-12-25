package events

import (
	"sync"
	"time"
)

const (
	initialCaptureLimit = 8
	captureWindow       = time.Second
	fastCapture         = 50 * time.Millisecond
	slowCapture         = 100 * time.Millisecond
)

type captureAdmission struct {
	mu        sync.Mutex
	limit     int
	inFlight  int
	window    time.Time
	saturated bool
	completed int
	fast      int
	slow      int
}

// The limit is fixed unless adaptive admission supplies a start time.
func (a *captureAdmission) acquire(now time.Time, ceiling int, pressure func() bool) (bool, int) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.limit == 0 {
		a.limit = ceiling
		if !now.IsZero() {
			a.limit = min(initialCaptureLimit, ceiling)
			a.window = now
		}
	}
	if !now.IsZero() && now.Sub(a.window) >= captureWindow {
		a.adjust(now, ceiling, pressure != nil && pressure())
	}
	if a.inFlight >= a.limit {
		a.saturated = true
		return false, a.limit
	}
	a.inFlight++
	return true, a.limit
}

// adjust runs with the lock held. Lowering the limit lets admitted work drain
// and immediately restricts new work.
func (a *captureAdmission) adjust(now time.Time, ceiling int, pressure bool) {
	stalled := a.saturated && a.completed == 0 && a.inFlight >= a.limit
	manySlow := a.slow >= max(2, a.completed/4)
	fastEnough := a.completed >= a.limit && a.fast >= a.completed-a.completed/10
	switch {
	case pressure || stalled || manySlow:
		a.limit = max(1, a.limit/2)
	case a.saturated && fastEnough && now.Sub(a.window) < 2*captureWindow:
		a.limit = min(ceiling, a.limit+max(1, a.limit/4))
	}
	a.window = now
	a.saturated = false
	a.completed = 0
	a.fast = 0
	a.slow = 0
}

func (a *captureAdmission) release(elapsed time.Duration, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.inFlight--
	if a.window.IsZero() {
		return
	}
	a.completed++
	switch {
	case err != nil || elapsed >= slowCapture:
		a.slow++
	case elapsed <= fastCapture:
		a.fast++
	}
}
