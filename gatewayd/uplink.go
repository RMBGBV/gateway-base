package main

import (
	"context"
	"log"
	"sync"
	"time"
)

type linkHealth struct {
	healthy   bool
	known     bool
	streak    int // consecutive results that disagree with healthy
	lastProbe time.Time
	lastError string
}

type UplinkStatus struct {
	Mode    string            `json:"mode"`
	Active  string            `json:"active"`
	Online  bool              `json:"online"`
	Backup  bool              `json:"usingBackup"`
	Reasons map[string]string `json:"problems,omitempty"`
}

// Uplink sends traffic over the first interface that really reaches the internet.
type Uplink struct {
	p      Platform
	mu     sync.Mutex
	mode   string
	health map[string]*linkHealth
	active string
	kick   chan struct{}
	now    func() time.Time
}

func NewUplink(p Platform, mode string) *Uplink {
	return &Uplink{p: p, mode: mode, health: map[string]*linkHealth{}, kick: make(chan struct{}, 1), now: time.Now}
}

func (u *Uplink) SetMode(mode string) {
	u.mu.Lock()
	u.mode = mode
	u.mu.Unlock()
	select {
	case u.kick <- struct{}{}:
	default:
	}
}

func (u *Uplink) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		u.step(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-u.kick:
		}
	}
}

// Probes cost data, so LTE is checked rarely while it works.
func probeEvery(iface string, h *linkHealth) time.Duration {
	if iface == "ppp0" && h.healthy && h.streak == 0 {
		return 5 * time.Minute
	}
	if iface == "ppp0" {
		return 30 * time.Second
	}
	return 10 * time.Second
}

func (u *Uplink) step(ctx context.Context) {
	u.mu.Lock()
	order := uplinkOrder[u.mode]
	u.mu.Unlock()
	choice, firstWithRoute := "", ""
	for _, iface := range order {
		if !u.p.HasRoute(iface) {
			u.mu.Lock()
			u.health[iface] = &linkHealth{lastError: "not connected"}
			u.mu.Unlock()
			continue
		}
		if firstWithRoute == "" {
			firstWithRoute = iface
		}
		if u.check(ctx, iface) {
			choice = iface
			break // no need to spend data on lower choices
		}
	}
	if choice == "" {
		choice = firstWithRoute
	}
	if choice != "" {
		if err := u.p.Prefer(choice); err != nil {
			log.Printf("uplink: prefer %s: %v", choice, err)
			return
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if choice != u.active {
		log.Printf("uplink: %q -> %q (mode %s)", u.active, choice, u.mode)
		u.active = choice
	}
}

func (u *Uplink) check(ctx context.Context, iface string) bool {
	u.mu.Lock()
	h := u.health[iface]
	if h == nil {
		h = &linkHealth{}
		u.health[iface] = h
	}
	due := !h.known || u.now().Sub(h.lastProbe) >= probeEvery(iface, h)
	healthy := h.healthy
	u.mu.Unlock()
	if !due {
		return healthy
	}
	pctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	err := u.p.Probe(pctx, iface)
	cancel()
	u.mu.Lock()
	defer u.mu.Unlock()
	h.lastProbe = u.now()
	h.lastError = ""
	if err != nil {
		h.lastError = err.Error()
	}
	switch ok := err == nil; {
	case !h.known:
		h.known, h.healthy = true, ok
	case ok == h.healthy:
		h.streak = 0
	default:
		if h.streak++; h.streak >= 2 { // one odd result is not a change
			h.healthy, h.streak = ok, 0
		}
	}
	return h.healthy
}

func (u *Uplink) Status() UplinkStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	s := UplinkStatus{Mode: u.mode, Active: u.active, Reasons: map[string]string{}}
	if h := u.health[u.active]; h != nil {
		s.Online = h.healthy
	}
	s.Backup = u.active != "" && u.active != uplinkOrder[u.mode][0]
	for _, i := range uplinkOrder[u.mode] {
		if h := u.health[i]; h != nil && h.lastError != "" {
			s.Reasons[i] = h.lastError
		}
	}
	return s
}
