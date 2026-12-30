package main

import (
	"context"
	"time"
)

// Uplink modes. The first interface is preferred, the rest are fallbacks.
var uplinkOrder = map[string][]string{
	"lte":      {"ppp0", "eth0"},
	"wifi":     {"wlan0", "ppp0"},
	"ethernet": {"eth0", "ppp0"},
}

type LTE struct {
	Present    bool   `json:"present"`
	State      string `json:"state"`
	Operator   string `json:"operator,omitempty"`
	Technology string `json:"technology,omitempty"`
	Signal     int    `json:"signalPercent"`
}
type Bluetooth struct {
	Present bool `json:"present"`
	Powered bool `json:"powered"`
}
type Thread struct {
	Present     bool   `json:"present"`
	State       string `json:"state"`
	NetworkName string `json:"networkName,omitempty"`
	Routers     int    `json:"routers"`
}
type Battery struct {
	Present     bool    `json:"present"`
	Percent     int     `json:"percent"`
	Status      string  `json:"status,omitempty"`
	Temperature float64 `json:"temperatureC"`
	PluggedIn   bool    `json:"pluggedIn"`
}
type NetLink struct {
	Interface string `json:"interface"`
	Up        bool   `json:"up"`
	Address   string `json:"address,omitempty"`
	HasRoute  bool   `json:"hasRoute"`
}
type Hardware struct {
	LTE       LTE       `json:"lte"`
	Bluetooth Bluetooth `json:"bluetooth"`
	Thread    Thread    `json:"thread"`
	Battery   Battery   `json:"battery"`
	Links     []NetLink `json:"links"`
}
type BLEDevice struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
	RSSI    int    `json:"rssi"`
}
type WiFiNetwork struct {
	SSID    string `json:"ssid"`
	Signal  int    `json:"signalPercent"`
	Secured bool   `json:"secured"`
}

// WiFiChange is an applied but unconfirmed Wi-Fi change.
type WiFiChange interface {
	Commit() error
	Rollback() error
}

// Platform is everything that touches the machine, so the API can run against a fake.
type Platform interface {
	Hardware(ctx context.Context) Hardware
	ScanBLE(ctx context.Context, d time.Duration) ([]BLEDevice, error)
	ScanWiFi(ctx context.Context) ([]WiFiNetwork, error)
	JoinWiFi(ctx context.Context, ssid, password string, rollback time.Duration) (WiFiChange, error)
	ForgetWiFi() error
	SetThread(ctx context.Context, enabled bool) error
	// HasRoute reports whether the interface has a default route of its own.
	HasRoute(iface string) bool
	Probe(ctx context.Context, iface string) error
	Prefer(iface string) error
	Restart() error
}
