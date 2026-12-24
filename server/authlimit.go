package server

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// authLimiter is a small in-memory failure counter used to slow down online
// password guessing against /api/auth/login and /api/auth/change-password.
// It is keyed by both client IP and username, so one noisy source cannot lock
// out an innocent account and a single account cannot be sprayed from one IP.
type authLimiter struct {
	mu      sync.Mutex
	entries map[string]*authLimitEntry
}

type authLimitEntry struct {
	failures    int
	first       time.Time
	lockedUntil time.Time
}

const (
	authMaxFailures   = 10
	authFailureWindow = 15 * time.Minute
	authLockDuration  = 15 * time.Minute
)

func newAuthLimiter() *authLimiter {
	return &authLimiter{entries: map[string]*authLimitEntry{}}
}

func requestClientIP(r *http.Request) string {
	addr := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

func (l *authLimiter) allow(keys ...string) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	var retry time.Duration
	for _, key := range keys {
		if key == "" {
			continue
		}
		e := l.entries[key]
		if e == nil {
			continue
		}
		if !e.lockedUntil.IsZero() {
			if now.Before(e.lockedUntil) {
				if d := e.lockedUntil.Sub(now); d > retry {
					retry = d
				}
				continue
			}
			delete(l.entries, key)
			continue
		}
		if now.Sub(e.first) > authFailureWindow {
			delete(l.entries, key)
		}
	}
	if retry > 0 {
		return false, retry
	}
	return true, 0
}

func (l *authLimiter) fail(keys ...string) {
	if l == nil {
		return
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, key := range keys {
		if key == "" {
			continue
		}
		e := l.entries[key]
		if e == nil || now.Sub(e.first) > authFailureWindow {
			e = &authLimitEntry{first: now}
			l.entries[key] = e
		}
		e.failures++
		if e.failures >= authMaxFailures {
			e.lockedUntil = now.Add(authLockDuration)
		}
	}
}

func (l *authLimiter) success(keys ...string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, key := range keys {
		delete(l.entries, key)
	}
}

func (s *Server) authLimitKeys(r *http.Request, username string) []string {
	return []string{"ip:" + requestClientIP(r), "user:" + strings.ToLower(strings.TrimSpace(username))}
}
