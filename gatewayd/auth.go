package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"sync"
	"time"
)

const (
	sessionLife = 8 * time.Hour
	maxFailures = 5
)

type Auth struct {
	mu       sync.Mutex
	pin      [32]byte
	sessions map[[32]byte]time.Time
	failures int
	lockedTo time.Time
	now      func() time.Time
}

func NewAuth(pin string) *Auth {
	return &Auth{pin: sha256.Sum256([]byte(pin)), sessions: map[[32]byte]time.Time{}, now: time.Now}
}

// Login returns a token, or how long to wait after too many wrong PINs.
func (a *Auth) Login(pin string) (token string, wait time.Duration, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if now.Before(a.lockedTo) {
		return "", a.lockedTo.Sub(now), false
	}
	h := sha256.Sum256([]byte(pin))
	if subtle.ConstantTimeCompare(h[:], a.pin[:]) != 1 {
		a.failures++
		if a.failures >= maxFailures {
			// 1, 2, 4 ... minutes, at most about an hour
			a.lockedTo = now.Add(time.Minute << min(a.failures-maxFailures, 6))
			return "", a.lockedTo.Sub(now), false
		}
		return "", 0, false
	}
	a.failures = 0
	for k, exp := range a.sessions {
		if now.After(exp) {
			delete(a.sessions, k)
		}
	}
	b := make([]byte, 32)
	rand.Read(b)
	token = base64.RawURLEncoding.EncodeToString(b)
	a.sessions[sha256.Sum256([]byte(token))] = now.Add(sessionLife)
	return token, 0, true
}

func (a *Auth) Valid(token string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[sha256.Sum256([]byte(token))]
	return ok && a.now().Before(exp)
}

func (a *Auth) Logout(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, sha256.Sum256([]byte(token)))
}
