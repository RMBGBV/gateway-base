package main

import (
	"context"
	"errors"
	"sync"
	"time"
)

// fake simulates the hardware for tests and app development.
type fake struct {
	mu        sync.Mutex
	routes    map[string]bool
	broken    map[string]bool
	probes    map[string]int
	preferred string
	thread    bool
	wifi      string
	delay     time.Duration
}

func newFake() *fake {
	return &fake{routes: map[string]bool{"ppp0": true, "eth0": true}, broken: map[string]bool{}, probes: map[string]int{}, delay: time.Second}
}

func (f *fake) Hardware(context.Context) Hardware {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := Hardware{LTE: LTE{true, "connected", "Demo Mobile", "lte", 78}, Bluetooth: Bluetooth{true, true},
		Thread: Thread{Present: true, State: "disabled"}, Battery: Battery{true, 54, "Not charging", 32.6, true}}
	if f.thread {
		h.Thread = Thread{true, "leader", "GW-DEMO", 1}
	}
	for _, n := range []string{"eth0", "wlan0", "ppp0"} {
		h.Links = append(h.Links, NetLink{Interface: n, Up: f.routes[n], HasRoute: f.routes[n]})
	}
	return h
}
func (f *fake) ScanBLE(ctx context.Context, d time.Duration) ([]BLEDevice, error) {
	time.Sleep(f.delay)
	return []BLEDevice{{"C0:11:22:33:44:55", "Sensor 0042", -48}, {"D0:11:22:33:44:66", "", -81}}, nil
}
func (f *fake) ScanWiFi(context.Context) ([]WiFiNetwork, error) {
	time.Sleep(f.delay)
	return []WiFiNetwork{{"Office", 82, true}, {"Guest", 51, false}}, nil
}

type fakeChange struct {
	f         *fake
	old       string
	committed bool
}

func (c *fakeChange) Commit() error { c.committed = true; return nil }
func (c *fakeChange) Rollback() error {
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	c.f.wifi = c.old
	c.f.routes["wlan0"] = c.old != ""
	return nil
}
func (f *fake) JoinWiFi(ctx context.Context, ssid, pw string, _ time.Duration) (WiFiChange, error) {
	time.Sleep(f.delay)
	if pw == "wrongpassword" {
		return nil, errors.New("could not join: check the Wi-Fi password")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c := &fakeChange{f: f, old: f.wifi}
	f.wifi = ssid
	f.routes["wlan0"] = true
	return c, nil
}
func (f *fake) ForgetWiFi() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wifi = ""
	f.routes["wlan0"] = false
	return nil
}
func (f *fake) SetThread(_ context.Context, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.thread = on
	return nil
}
func (f *fake) HasRoute(i string) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.routes[i] }
func (f *fake) Probe(_ context.Context, i string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probes[i]++
	if f.broken[i] {
		return errors.New("no internet")
	}
	return nil
}
func (f *fake) Prefer(i string) error { f.mu.Lock(); defer f.mu.Unlock(); f.preferred = i; return nil }
func (f *fake) Restart() error        { return nil }
