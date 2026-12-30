package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

const (
	nmDest   = "org.freedesktop.NetworkManager"
	nmPath   = "/org/freedesktop/NetworkManager"
	mmDest   = "org.freedesktop.ModemManager1"
	bzDest   = "org.bluez"
	bzPath   = "/org/bluez/hci0"
	otbrURL  = "http://127.0.0.1:8081"
	wifiName = "gateway-wifi"

	ourMetric   = 5   // wins over every route set by the system
	ourProtocol = 201 // marks routes owned by gatewayd
)

type linuxPlatform struct {
	bus  *dbus.Conn
	http *http.Client
}

func newPlatform() (Platform, error) {
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	return &linuxPlatform{bus: bus, http: &http.Client{Timeout: 4 * time.Second}}, nil
}

func readSerial() string {
	b, _ := os.ReadFile("/proc/device-tree/serial-number")
	return strings.Trim(string(b), "\x00\n ")
}

type objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant

func (l *linuxPlatform) managed(ctx context.Context, dest, path string) (objects, error) {
	o := objects{}
	err := l.bus.Object(dest, dbus.ObjectPath(path)).CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&o)
	return o, err
}

func get[T any](m map[string]dbus.Variant, k string) T {
	v, _ := m[k].Value().(T)
	return v
}

func (l *linuxPlatform) Hardware(ctx context.Context) Hardware {
	return Hardware{LTE: l.lte(ctx), Bluetooth: l.bluetooth(ctx), Thread: l.threadStatus(ctx), Battery: battery(), Links: links()}
}

var modemStates = map[int32]string{-1: "failed", 0: "unknown", 1: "starting", 2: "SIM locked", 3: "disabled", 4: "disabling", 5: "enabling",
	6: "enabled", 7: "searching", 8: "registered", 9: "disconnecting", 10: "connecting", 11: "connected"}

func (l *linuxPlatform) lte(ctx context.Context) LTE {
	o, err := l.managed(ctx, mmDest, "/org/freedesktop/ModemManager1")
	if err != nil {
		return LTE{State: "modem service not running"}
	}
	for _, ifs := range o {
		m, ok := ifs[mmDest+".Modem"]
		if !ok {
			continue
		}
		r := LTE{Present: true, State: modemStates[get[int32](m, "State")], Operator: get[string](ifs[mmDest+".Modem.Modem3gpp"], "OperatorName")}
		if q := get[[]any](m, "SignalQuality"); len(q) == 2 {
			n, _ := q[0].(uint32)
			r.Signal = int(n)
		}
		switch t := get[uint32](m, "AccessTechnologies"); {
		case t&(1<<14) != 0:
			r.Technology = "LTE"
		case t&(0xF<<5) != 0:
			r.Technology = "3G"
		case t != 0:
			r.Technology = "2G"
		}
		return r
	}
	return LTE{State: "modem not found"}
}

func (l *linuxPlatform) bluetooth(ctx context.Context) Bluetooth {
	o, err := l.managed(ctx, bzDest, "/")
	if err != nil {
		return Bluetooth{}
	}
	a, ok := o[bzPath][bzDest+".Adapter1"]
	return Bluetooth{Present: ok, Powered: get[bool](a, "Powered")}
}

func (l *linuxPlatform) ScanBLE(ctx context.Context, d time.Duration) ([]BLEDevice, error) {
	a := l.bus.Object(bzDest, bzPath)
	filter := map[string]dbus.Variant{"Transport": dbus.MakeVariant("le"), "DuplicateData": dbus.MakeVariant(true)}
	if err := a.CallWithContext(ctx, bzDest+".Adapter1.SetDiscoveryFilter", 0, filter).Err; err != nil {
		return nil, fmt.Errorf("Bluetooth is not ready: %w", err)
	}
	if err := a.CallWithContext(ctx, bzDest+".Adapter1.StartDiscovery", 0).Err; err != nil {
		return nil, fmt.Errorf("Bluetooth scan failed: %w", err)
	}
	defer a.Call(bzDest+".Adapter1.StopDiscovery", 0)
	select {
	case <-time.After(d):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	o, err := l.managed(ctx, bzDest, "/")
	if err != nil {
		return nil, err
	}
	out := []BLEDevice{}
	for _, ifs := range o {
		p, ok := ifs[bzDest+".Device1"]
		if _, seen := p["RSSI"]; !ok || !seen { // RSSI is only set for devices heard in this scan
			continue
		}
		out = append(out, BLEDevice{Address: get[string](p, "Address"), Name: get[string](p, "Name"), RSSI: int(get[int16](p, "RSSI"))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RSSI > out[j].RSSI })
	return out, nil
}

func (l *linuxPlatform) otbr(ctx context.Context, method, path string, body, into any) error {
	var rd bytes.Buffer
	if body != nil {
		json.NewEncoder(&rd).Encode(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, otbrURL+path, &rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := l.http.Do(req)
	if err != nil {
		return errors.New("the Thread service is not running")
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("Thread service: %s %s: %s", method, path, res.Status)
	}
	if into != nil {
		return json.NewDecoder(res.Body).Decode(into)
	}
	return nil
}

func (l *linuxPlatform) threadStatus(ctx context.Context) Thread {
	var n struct {
		State       string `json:"state"`
		NetworkName string `json:"networkName"`
		RouterCount int    `json:"routerCount"`
	}
	if l.otbr(ctx, "GET", "/node", nil, &n) != nil {
		return Thread{State: "not running"}
	}
	return Thread{Present: true, State: n.State, NetworkName: n.NetworkName, Routers: n.RouterCount}
}

func (l *linuxPlatform) SetThread(ctx context.Context, on bool) error {
	cur := l.threadStatus(ctx)
	if !cur.Present {
		return errors.New("the Thread service is not running")
	}
	if on == (cur.State != "disabled") {
		return nil
	}
	want := "disable"
	if on {
		want = "enable"
		if err := l.ensureThreadNetwork(ctx); err != nil {
			return err
		}
	}
	return l.otbr(ctx, "PUT", "/node/state", want, nil)
}

// ensureThreadNetwork creates a network with its own random keys on a gateway that has none.
func (l *linuxPlatform) ensureThreadNetwork(ctx context.Context) error {
	var cur struct {
		NetworkName string `json:"networkName"`
	}
	// without a network the service answers "204 No Content", which leaves cur empty
	if err := l.otbr(ctx, "GET", "/node/dataset/active", nil, &cur); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if cur.NetworkName != "" {
		return nil
	}
	id := make([]byte, 2)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	name := fmt.Sprintf("Gateway-%X", id)
	log.Printf("thread: creating network %s", name)
	return l.otbr(ctx, "PUT", "/node/dataset/active", map[string]string{"networkName": name}, nil)
}

func (l *linuxPlatform) Restart() error {
	return l.bus.Object("org.freedesktop.login1", "/org/freedesktop/login1").Call("org.freedesktop.login1.Manager.Reboot", 0, false).Err
}

func links() []NetLink {
	out := []NetLink{}
	for _, n := range []string{"eth0", "wlan0", "ppp0"} {
		k := NetLink{Interface: n}
		if i, err := net.InterfaceByName(n); err == nil {
			k.Up = i.Flags&net.FlagRunning != 0
			addrs, _ := i.Addrs()
			for _, a := range addrs {
				if x, ok := a.(*net.IPNet); ok && x.IP.To4() != nil {
					k.Address = x.IP.String()
					break
				}
			}
			_, k.HasRoute = systemRoute(n)
		}
		out = append(out, k)
	}
	return out
}

func isDefault(r netlink.Route) bool {
	if r.Dst == nil {
		return true
	}
	ones, _ := r.Dst.Mask.Size()
	return ones == 0 && r.Dst.IP.IsUnspecified()
}

// systemRoute finds the default route that the system (not we) set for an interface.
func systemRoute(iface string) (netlink.Route, bool) {
	k, err := netlink.LinkByName(iface)
	if err != nil {
		return netlink.Route{}, false
	}
	rs, _ := netlink.RouteList(k, netlink.FAMILY_V4)
	for _, r := range rs {
		if isDefault(r) && r.Protocol != ourProtocol {
			return r, true
		}
	}
	return netlink.Route{}, false
}

func (l *linuxPlatform) HasRoute(iface string) bool { _, ok := systemRoute(iface); return ok }

func (l *linuxPlatform) Prefer(iface string) error {
	sys, ok := systemRoute(iface)
	if !ok {
		return errors.New("no route")
	}
	all, err := netlink.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{Protocol: ourProtocol}, netlink.RT_FILTER_PROTOCOL)
	if err != nil {
		return err
	}
	for _, r := range all {
		if isDefault(r) && r.LinkIndex == sys.LinkIndex && r.Gw.Equal(sys.Gw) {
			return nil
		}
	}
	_, any4, _ := net.ParseCIDR("0.0.0.0/0")
	return netlink.RouteReplace(&netlink.Route{LinkIndex: sys.LinkIndex, Gw: sys.Gw, Src: sys.Src, Scope: sys.Scope, Dst: any4, Priority: ourMetric, Protocol: ourProtocol})
}

// Probe checks real internet access through one interface. Wi-Fi and Ethernet check the
// server's certificate so a hotel-style login page does not count; LTE only connects, to save data.
func (l *linuxPlatform) Probe(ctx context.Context, iface string) error {
	d := net.Dialer{Control: func(_, _ string, c syscall.RawConn) error {
		var e error
		if err := c.Control(func(fd uintptr) { e = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, iface) }); err != nil {
			return err
		}
		return e
	}}
	for _, t := range []struct{ addr, name string }{{"1.1.1.1:443", "one.one.one.one"}, {"9.9.9.9:443", "dns.quad9.net"}} {
		tctx, cancel := context.WithTimeout(ctx, 2900*time.Millisecond)
		c, err := d.DialContext(tctx, "tcp4", t.addr)
		if err == nil && iface != "ppp0" {
			tc := tls.Client(c, &tls.Config{ServerName: t.name, InsecureSkipVerify: true, VerifyConnection: verifyIgnoringClock(t.name)})
			err = tc.HandshakeContext(tctx)
		}
		if c != nil {
			c.Close()
		}
		cancel()
		if err == nil {
			return nil
		}
	}
	return errors.New("connected, but no internet")
}

// The clock may be wrong at boot, so check the chain as of the certificate's own start date.
func verifyIgnoringClock(name string) func(tls.ConnectionState) error {
	return func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return errors.New("no certificate")
		}
		pool := x509.NewCertPool()
		for _, c := range cs.PeerCertificates[1:] {
			pool.AddCert(c)
		}
		_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{DNSName: name, Intermediates: pool, CurrentTime: cs.PeerCertificates[0].NotBefore.Add(time.Hour)})
		return err
	}
}
