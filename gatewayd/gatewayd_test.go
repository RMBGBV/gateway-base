package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flynn/noise"
)

func TestLockoutAndExpiry(t *testing.T) {
	a := NewAuth("12345678")
	now := time.Unix(1e9, 0)
	a.now = func() time.Time { return now }
	for i := 0; i < maxFailures; i++ {
		if _, _, ok := a.Login("00000000"); ok {
			t.Fatal("wrong PIN accepted")
		}
	}
	if _, wait, ok := a.Login("12345678"); ok || wait <= 0 {
		t.Fatal("must be locked, even for the right PIN")
	}
	now = now.Add(61 * time.Second)
	tok, _, ok := a.Login("12345678")
	if !ok || !a.Valid(tok) || a.Valid("") || a.Valid("x") {
		t.Fatal("login after the lock failed")
	}
	now = now.Add(sessionLife + time.Second)
	if a.Valid(tok) {
		t.Fatal("expired session accepted")
	}
}

func TestFailover(t *testing.T) {
	f := newFake()
	f.routes = map[string]bool{"wlan0": true, "ppp0": true}
	u := NewUplink(f, "wifi")
	now := time.Unix(1e9, 0)
	u.now = func() time.Time { return now }
	step := func() string { u.step(context.Background()); now = now.Add(11 * time.Second); return f.preferred }
	if step() != "wlan0" || f.probes["ppp0"] != 0 {
		t.Fatal("must use Wi-Fi and spend no LTE data")
	}
	f.broken["wlan0"] = true // Wi-Fi stays connected but the internet is gone
	if step() != "wlan0" {
		t.Fatal("one failure must not switch")
	}
	if step() != "ppp0" || !u.Status().Backup || !u.Status().Online {
		t.Fatal("must switch to LTE after two failures")
	}
	f.broken["wlan0"] = false
	step()
	if step() != "wlan0" {
		t.Fatal("must return to Wi-Fi")
	}
	f.routes["wlan0"] = false
	if step() != "ppp0" {
		t.Fatal("lost link must switch at once")
	}
	n := f.probes["ppp0"]
	for i := 0; i < 20; i++ {
		step()
	}
	if f.probes["ppp0"]-n > 1 {
		t.Fatalf("LTE probed %d times in under 4 minutes", f.probes["ppp0"]-n)
	}
}

type client struct {
	t     *testing.T
	h     http.Handler
	token string
}

func (c *client) do(method, path, body string, want int) map[string]any {
	c.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+c.token)
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	if w.Code != want {
		c.t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body)
	}
	m := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &m)
	return m
}

func setup(t *testing.T, rollback time.Duration) (*client, *fake, *Server) {
	f := newFake()
	f.delay = 0
	st := Store{t.TempDir()}
	cfg, err := st.Load(baseConfig())
	if err != nil {
		t.Fatal(err)
	}
	product, err := loadProduct("testdata/product.json")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{product: product, serial: "123456789", p: f, store: st, auth: NewAuth("12345678"), uplink: NewUplink(f, cfg.Uplink), cfg: cfg, rollback: rollback, setup: NewSetup(5*time.Minute, 0)}
	c := &client{t: t, h: s.Handler()}
	c.do("GET", "/v1/status", "", 401)
	c.do("PUT", "/v1/uplink", `{"mode":"ethernet"}`, 401)
	c.token = c.do("POST", "/v1/session", `{"pin":"12345678"}`, 200)["token"].(string)
	return c, f, s
}

func TestConfig(t *testing.T) {
	c, f, s := setup(t, time.Minute)
	for _, bad := range []string{`{"name":"a name that is far too long to advertise"}`, `{"nope":1}`, `{"ring":{"color":"blue","brightness":1}}`,
		`{"ring":{"color":"green","brightness":9}}`, `{"fields":{"nope":"x"}}`, `{"fields":{"siteId":"a b"}}`, `{"fields":{"sensor":"x"}}`, `{"fields":{"interval":"2h"}}`} {
		c.do("PATCH", "/v1/config", bad, 400)
	}
	c.do("PATCH", "/v1/config", `{"name":"Front desk","thread":true,"battery":true,"ring":{"color":"purple","brightness":0},"fields":{"siteId":"S-1","interval":"1h"}}`, 200)
	c.do("PATCH", "/v1/config", `{"fields":{"interval":""}}`, 200)
	got, _ := s.store.Load(baseConfig())
	if got.Name != "Front desk" || !got.Thread || !got.Battery || got.Ring != (Ring{"purple", 0}) || !f.thread || len(got.Fields) != 1 || got.Fields["siteId"] != "S-1" {
		t.Fatalf("not saved: %+v", got)
	}
	if s.Name() != "Front desk" || s.ring(true, 0) != ringOnline {
		t.Fatal("name and ring preview must follow")
	}
	if fi, _ := os.Stat(filepath.Join(s.store.dir, "config.json")); fi.Mode().Perm() != 0o600 {
		t.Fatal("config must be private")
	}
}

func TestProduct(t *testing.T) {
	p, err := loadProduct("testdata/product.json")
	c, err2 := p.start()
	if err != nil || err2 != nil || c.Ring.Color != "white" || c.Uplink != "lte" {
		t.Fatal(err, err2, c)
	}
	if p, err := loadProduct("testdata/none.json"); err != nil || len(p.Fields) != 0 {
		t.Fatal("the base must work without a product")
	}
	for _, bad := range []string{`{`, `{"nope":1}`, `{"fields":[{"key":"a","type":"text"}]}`, `{"fields":[{"key":"a","label":"A","type":"choice"}]}`,
		`{"fields":[{"key":"a","label":"A","type":"text","pattern":"("}]}`, `{"defaults":{"uplink":"x"}}`} {
		f := filepath.Join(t.TempDir(), "p.json")
		os.WriteFile(f, []byte(bad), 0o600)
		if _, err := loadProduct(f); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestCharger(t *testing.T) {
	ok := batteryState{pluggedIn: true, percent: 50, temp: 250, known: true}
	with := func(f func(*batteryState)) batteryState { s := ok; f(&s); return s }
	for _, x := range []struct {
		name              string
		enabled, charging bool
		s                 batteryState
		r9                byte
		charge, off       bool
	}{
		{"normal", true, true, ok, 0x64, true, false},
		{"switched off", false, true, ok, 0x44, false, true},
		{"switched off while it is the only power", false, true, with(func(s *batteryState) { s.pluggedIn = false }), 0x44, false, false},
		{"hot", true, true, with(func(s *batteryState) { s.temp = 450 }), 0x44, false, false},
		{"still warm", true, false, with(func(s *batteryState) { s.temp = 420 }), 0x44, false, false},
		{"cooled down", true, false, with(func(s *batteryState) { s.temp = 390 }), 0x44, true, false},
		{"freezing", true, true, with(func(s *batteryState) { s.temp = -10 }), 0x44, false, false},
		{"temperature unknown", true, true, with(func(s *batteryState) { s.known = false }), 0x44, false, false},
		{"empty and unplugged", true, true, with(func(s *batteryState) { s.percent = 9; s.pluggedIn = false }), 0x44, true, true},
		{"empty and plugged in: charges", true, true, with(func(s *batteryState) { s.percent = 5 }), 0x64, true, false},
	} {
		r3, r9, charge := chargerWants(x.enabled, x.charging, x.s, 0x3a, x.r9)
		if charge != x.charge || (r3&chgEnable != 0) != x.charge || (r9&batteryOff != 0) != x.off || r3&^chgEnable != 0x2a || r9&^batteryOff != 0x44 {
			t.Errorf("%s: %#x %#x %v", x.name, r3, r9, charge)
		}
	}
}

func TestUplinkConfirm(t *testing.T) {
	c, f, s := setup(t, time.Minute)
	c.do("PUT", "/v1/uplink", `{"mode":"wifi"}`, 400)
	c.do("PUT", "/v1/uplink", `{"mode":"wifi","wifi":{"ssid":"Home","password":"short"}}`, 400)
	c.do("PUT", "/v1/uplink", `{"mode":"wifi","wifi":{"ssid":"Home","password":"wrongpassword"}}`, 422)
	c.do("PUT", "/v1/uplink", `{"mode":"wifi","wifi":{"ssid":"Home","password":"goodpassword"}}`, 200)
	c.do("PUT", "/v1/uplink", `{"mode":"lte"}`, 409)
	if got, _ := s.store.Load(baseConfig()); got.Uplink != "lte" {
		t.Fatal("saved before confirmation")
	}
	c.do("POST", "/v1/uplink/confirm", "", 200)
	if s.ring(true, 0) != ringSuccess {
		t.Fatal("the ring must show that the connection works")
	}
	c.do("POST", "/v1/uplink/confirm", "", 409)
	b, _ := os.ReadFile(filepath.Join(s.store.dir, "config.json"))
	if got, _ := s.store.Load(baseConfig()); got.Uplink != "wifi" || strings.Contains(string(b), "goodpassword") {
		t.Fatalf("bad config: %s", b)
	}
	c.do("PUT", "/v1/uplink", `{"mode":"lte"}`, 200)
	c.do("POST", "/v1/uplink/confirm", "", 200)
	if f.wifi != "" {
		t.Fatal("Wi-Fi must be forgotten when leaving Wi-Fi mode")
	}
}

func TestUplinkRollsBack(t *testing.T) {
	c, f, s := setup(t, 30*time.Millisecond)
	c.do("PUT", "/v1/uplink", `{"mode":"wifi","wifi":{"ssid":"Home","password":"goodpassword"}}`, 200)
	time.Sleep(150 * time.Millisecond)
	c.do("POST", "/v1/uplink/confirm", "", 409)
	if s.uplink.Status().Mode != "lte" || f.HasRoute("wlan0") {
		t.Fatal("unconfirmed change was kept")
	}
}

func TestIdentityIsStable(t *testing.T) {
	s := Store{t.TempDir()}
	p1, e1 := s.SetupPIN()
	p2, e2 := s.SetupPIN()
	_, f1, e3 := s.Certificate("X")
	_, f2, e4 := s.Certificate("X")
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || p1 != p2 || len(p1) != 8 || f1 != f2 {
		t.Fatal("PIN and certificate must be created once and kept")
	}
}

func TestSetupWindow(t *testing.T) {
	c, _, s := setup(t, time.Minute)
	now := time.Now()
	s.setup.now = func() time.Time { return now }
	now = now.Add(5*time.Minute + time.Second)
	c.do("POST", "/v1/session", `{"pin":"12345678"}`, 403)
	c.do("GET", "/v1/status", "", 200) // started in time, may finish
	now = now.Add(setupGrace)
	c.do("GET", "/v1/status", "", 401)
	s.setup.Reopen()
	c.do("GET", "/v1/status", "", 200)
	if NewSetup(5*time.Minute, 6*time.Minute).Open() {
		t.Fatal("restarting the daemon must not reopen setup")
	}
}

func TestFinishClosesSetup(t *testing.T) {
	c, _, s := setup(t, time.Minute)
	c.do("PUT", "/v1/uplink", `{"mode":"ethernet"}`, 200)
	c.do("POST", "/v1/setup/finish", "", 409)
	c.do("POST", "/v1/uplink/confirm", "", 200)
	c.do("POST", "/v1/setup/finish", "", 200)
	time.Sleep(600 * time.Millisecond)
	if s.setup.Open() || s.setup.Usable() {
		t.Fatal("setup must be closed")
	}
	c.do("GET", "/v1/status", "", 401)
}

// phone is the app's side of the setup link.
type phone struct {
	t        *testing.T
	l        *Link
	got      chan []byte
	enc, dec *noise.CipherState
}

func newPhone(t *testing.T, s *Server, key []byte) *phone {
	p := &phone{t: t, got: make(chan []byte, 8)}
	var buf []byte
	p.l = NewLink(key, s.Handler(), s.setup, func() int { return 20 }, func(b []byte) {
		if len(b) > 20 {
			t.Errorf("packet of %d bytes", len(b))
		}
		if buf = append(buf, b[1:]...); b[0] == 1 {
			p.got <- buf
			buf = nil
		}
	})
	return p
}

func (p *phone) send(m []byte) (err error) {
	for len(m) > 0 {
		n := min(19, len(m))
		last := byte(0)
		if n == len(m) {
			last = 1
		}
		err = p.l.Receive(append([]byte{last}, m[:n]...))
		m = m[n:]
	}
	return err
}

func (p *phone) hello(key []byte) []byte {
	hs, _ := noise.NewHandshakeState(noise.Config{CipherSuite: noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256),
		Pattern: noise.HandshakeNN, Initiator: true, Prologue: []byte(linkPrologue), PresharedKey: key})
	m, _, _, _ := hs.WriteMessage(nil, nil)
	p.send(append([]byte{msgHandshake}, m...))
	r := <-p.got
	if r[0] == msgHandshake {
		var err error
		if _, p.enc, p.dec, err = hs.ReadMessage(nil, r[1:]); err != nil {
			p.t.Fatal(err)
		}
	}
	return r
}

func (p *phone) ask(q string) string {
	c, _ := p.enc.Encrypt(nil, nil, []byte(q))
	if err := p.send(append([]byte{msgData}, c...)); err != nil {
		p.t.Fatal(err)
	}
	b, err := p.dec.Decrypt(nil, nil, (<-p.got)[1:])
	if err != nil {
		p.t.Fatal(err)
	}
	return string(b)
}

func TestLink(t *testing.T) {
	_, _, s := setup(t, time.Minute)
	key := bytes.Repeat([]byte{7}, 32)
	p := newPhone(t, s, key)
	if r := p.hello(bytes.Repeat([]byte{8}, 32)); r[0] != msgRefused || string(r[1:]) != "key" || p.l.Trusted() {
		t.Fatal("a wrong key must be refused")
	}
	if p.send([]byte{msgData, 1, 2, 3}) == nil {
		t.Fatal("data without a session must be refused")
	}
	p.hello(key)
	if p.l.Trusted() {
		t.Fatal("a replayed greeting must not count as a session")
	}
	if a := p.ask(`{"id":1,"method":"PATCH","path":"/v1/config","body":{"name":"ST-7"}}`); !strings.Contains(a, `"status":200`) || !strings.Contains(a, "ST-7") {
		t.Fatal(a)
	}
	if a := p.ask(`{"id":2,"method":"GET","path":"/v1/nothing"}`); !strings.Contains(a, `"status":404`) {
		t.Fatal(a)
	}
	if !p.l.Trusted() {
		t.Fatal("must be trusted now")
	}
	c, _ := p.enc.Encrypt(nil, nil, []byte(`{"id":3,"method":"GET","path":"/v1/status"}`))
	c[4] ^= 1
	if p.send(append([]byte{msgData}, c...)) == nil {
		t.Fatal("a changed message must be refused")
	}
	s.setup.Finish()
	if r := newPhone(t, s, key).hello(key); r[0] != msgRefused || string(r[1:]) != "closed" {
		t.Fatal("setup is over, the greeting must be refused")
	}
}

func TestRing(t *testing.T) {
	for m := ringStarting; m <= ringOffline; m++ {
		for ms := 0; ms < 8000; ms += 45 {
			for _, l := range ringAt(m, time.Duration(ms)*time.Millisecond, Ring{"white", 3}) {
				if l[0] > ringMax || l[1] > ringMax || l[2] > ringMax {
					t.Fatalf("mode %d too bright: %v", m, l)
				}
			}
		}
	}
}

// The LED asks whether a phone is connected while a phone is logging in. Both hold a lock
// of their own and need the other's; this once stopped Bluetooth setup until a restart.
func TestLinkStateDuringHandshake(t *testing.T) {
	var owner sync.Mutex // stands for blePeripheral.mu
	psk := make([]byte, 32)
	setup := NewSetup(time.Hour, 0)
	mtu := func() int { owner.Lock(); defer owner.Unlock(); return 100 }
	l := NewLink(psk, http.NotFoundHandler(), setup, mtu, func([]byte) {})
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				owner.Lock()
				l.Trusted()
				owner.Unlock()
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 300; i++ {
			l.Receive([]byte{1, msgHandshake, 0}) // refused, which also sends an answer
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("deadlock")
	}
}
