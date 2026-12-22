package basicauth

import (
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Failed basic sign-ins: a client address with more than maxFails wrong
// passwords in one failWindow gets 429 until the window ends.
const (
	maxFails    = 10
	failWindow  = time.Minute
	maxTracked  = 10000 // addresses kept; a full table starts again
	retryHeader = "Retry-After"
)

type failure struct {
	count int
	start time.Time
}

// limiter counts the failed basic sign-ins of each client address.
type limiter struct {
	mu    sync.Mutex
	fails map[string]*failure
}

func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// blocked returns how long the address must wait, or 0.
func (l *limiter) blocked(addr string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.fails[addr]
	if f == nil || f.count < maxFails {
		return 0
	}
	if wait := f.start.Add(failWindow).Sub(now); wait > 0 {
		return wait
	}
	delete(l.fails, addr)
	return 0
}

// fail counts one failed sign-in of the address.
func (l *limiter) fail(addr string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fails == nil || len(l.fails) >= maxTracked {
		l.fails = map[string]*failure{}
	}
	f := l.fails[addr]
	if f == nil || now.Sub(f.start) >= failWindow {
		f = &failure{start: now}
		l.fails[addr] = f
	}
	f.count++
}

// TooMany answers 429 with the time to wait.
func TooMany(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set(retryHeader, strconv.Itoa(int(wait.Seconds())+1))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write([]byte(`{"error":"too many failed sign-ins, try again later"}` + "\n"))
}
