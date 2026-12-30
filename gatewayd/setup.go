package main

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Staff who signed in during the window may finish what they started.
const setupGrace = 15 * time.Minute

// Setup is the short time after power-on in which the gateway can be configured.
type Setup struct {
	mu       sync.Mutex
	window   time.Duration
	deadline time.Time
	finished bool
	now      func() time.Time
}

// NewSetup counts from power-on, so restarting the daemon does not reopen setup.
func NewSetup(window, uptime time.Duration) *Setup {
	return &Setup{window: window, deadline: time.Now().Add(window - uptime), now: time.Now}
}

// Open reports whether new sessions may start.
func (s *Setup) Open() bool { return s.Left() > 0 }

func (s *Setup) Left() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished {
		return 0
	}
	return max(0, s.deadline.Sub(s.now()))
}

// Usable reports whether a session that started in time may still go on.
func (s *Setup) Usable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.finished && s.now().Before(s.deadline.Add(setupGrace))
}

// Reopen starts the window again: with a battery, plugging in is what people see as power-on.
func (s *Setup) Reopen() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deadline, s.finished = s.now().Add(s.window), false
}

func (s *Setup) Finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finished = true
}

func uptime() time.Duration {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	first, _, _ := strings.Cut(string(b), " ")
	sec, _ := strconv.ParseFloat(first, 64)
	return time.Duration(sec * float64(time.Second))
}
