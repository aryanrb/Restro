package account

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/connecterr"
)

// Per-client limits on the public account RPCs (in process: one deployment = one
// process). Each signup costs a password hash, a restaurant and an email.
const (
	rateWindow       = time.Hour
	signupsPerClient = 5
	resetsPerClient  = 10
)

type limiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

func newLimiter() *limiter { return &limiter{hits: map[string][]time.Time{}} }

// allow records a hit for key if it is under max in the last rateWindow.
func (l *limiter) allow(now time.Time, key string, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	since := now.Add(-rateWindow)
	if len(l.hits) > 10000 { // forget idle keys now and then
		for k, hs := range l.hits {
			if len(hs) == 0 || !hs[len(hs)-1].After(since) {
				delete(l.hits, k)
			}
		}
	}
	hs := l.hits[key]
	i := 0
	for i < len(hs) && !hs[i].After(since) {
		i++
	}
	hs = hs[i:]
	if len(hs) >= max {
		l.hits[key] = hs
		return false
	}
	l.hits[key] = append(hs, now)
	return true
}

// check limits what for the request's client; an unknown client is not limited.
func (l *limiter) check(h http.Header, peer, what string, max int) error {
	client := clientAddr(h, peer)
	if client == "" || l.allow(time.Now(), what+":"+client, max) {
		return nil
	}
	return connecterr.New(connect.CodeResourceExhausted, restaurantv1.ErrorReason_ERROR_REASON_RATE_LIMITED, "too many requests; try again later")
}

// clientAddr is the caller's address: the entry the reverse proxy appended to
// X-Forwarded-For (the rightmost), else the peer. (Same rule as guest.)
func clientAddr(h http.Header, peer string) string {
	if xff := h.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
			return ip
		}
	}
	if host, _, err := net.SplitHostPort(peer); err == nil {
		return host
	}
	return peer
}
