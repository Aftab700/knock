package netlimit

import (
	"sync"
	"time"
)

const (
	sampleInterval = time.Second
	quietInterval  = 5 * time.Second
)

// Limit admits work without waiting for a free slot.
type Limit struct {
	minimum  int
	ceiling  int
	pressure func() bool

	mu       sync.Mutex
	active   int
	limit    int
	rejected int
	peak     int
	sampled  time.Time
	lastBusy time.Time
	lastUse  time.Time
}

func New(max int) *Limit {
	return NewAdaptive(max, max, nil)
}

func NewAdaptive(minimum, ceiling int, pressure func() bool) *Limit {
	if minimum < 1 || ceiling < minimum {
		panic("invalid admission limits")
	}
	return &Limit{minimum: minimum, ceiling: ceiling, limit: minimum, pressure: pressure}
}

func (l *Limit) Ceiling() int { return l.ceiling }

func (l *Limit) Acquire() bool {
	var now time.Time
	if l.minimum != l.ceiling {
		now = time.Now()
	}
	return l.acquire(now)
}

func (l *Limit) acquire(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !now.IsZero() && now.Sub(l.sampled) >= sampleInterval {
		l.adjust(now)
	}
	if l.active >= l.limit {
		l.rejected++
		return false
	}
	l.active++
	l.peak = max(l.peak, l.active)
	l.lastUse = now
	return true
}

func (l *Limit) adjust(now time.Time) {
	underPressure := l.pressure != nil && l.pressure()
	recent := now.Sub(l.sampled) < 2*sampleInterval
	switch {
	case underPressure:
		l.limit = max(l.minimum, l.limit/2)
	case recent && l.rejected >= max(1, l.limit/16):
		l.limit = min(l.ceiling, l.limit+max(1, l.limit/4))
		l.lastBusy = now
	case l.active == 0 && now.Sub(l.lastUse) >= quietInterval:
		l.limit = l.minimum
	case l.peak > l.limit/2:
		l.lastBusy = now
	case now.Sub(l.lastBusy) >= quietInterval:
		l.limit = max(l.minimum, l.limit-max(1, l.limit/4))
		l.lastBusy = now
	}
	l.sampled = now
	l.rejected = 0
	l.peak = l.active
}

func (l *Limit) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active > 0 {
		l.active--
	}
}
