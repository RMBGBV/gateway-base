package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed web
var webFiles embed.FS

//go:embed api/openapi.yaml
var openAPI []byte

const version = "0.4.2"

// rawKey is a WPA key in its derived form, accepted in place of a password.
var rawKey = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

type pendingChange struct {
	old, new Config
	wifi     WiFiChange
	timer    *time.Timer
	deadline time.Time
}

type Server struct {
	p        Platform
	store    Store
	auth     *Auth
	uplink   *Uplink
	serial   string
	product  Product
	rollback time.Duration
	setup    *Setup

	busy    sync.Mutex // one configuration change at a time
	mu      sync.Mutex // guards cfg and pending
	cfg     Config
	pending *pendingChange
	scan    sync.Mutex

	success  time.Time // the ring shows that a new connection works until then; guarded by mu
	preview  time.Time // the ring shows its chosen look until then; guarded by mu
	identify time.Time // the ring shows which unit this is until then; guarded by mu
}

type apiError struct {
	code int
	msg  string
}

func (e apiError) Error() string { return e.msg }

func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	static, _ := fs.Sub(webFiles, "web")
	m.Handle("GET /", http.FileServerFS(static))
	m.HandleFunc("GET /v1/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		w.Write(openAPI)
	})
	m.HandleFunc("GET /v1/info", handle(func(r *http.Request) (any, error) {
		return map[string]any{"product": "gateway", "version": version, "serial": s.serial, "name": s.Name(), "setupOpen": s.setup.Open()}, nil
	}))
	m.HandleFunc("POST /v1/session", s.login)
	m.HandleFunc("DELETE /v1/session", s.secure(func(r *http.Request) (any, error) {
		s.auth.Logout(bearer(r))
		return ok, nil
	}))
	m.HandleFunc("GET /v1/status", s.secure(s.status))
	m.HandleFunc("PATCH /v1/config", s.secure(s.patchConfig))
	m.HandleFunc("GET /v1/wifi/networks", s.secure(func(r *http.Request) (any, error) { return s.p.ScanWiFi(r.Context()) }))
	m.HandleFunc("PUT /v1/uplink", s.secure(s.setUplink))
	m.HandleFunc("POST /v1/uplink/confirm", s.secure(s.confirmUplink))
	m.HandleFunc("POST /v1/uplink/cancel", s.secure(func(r *http.Request) (any, error) {
		s.busy.Lock()
		defer s.busy.Unlock()
		if !s.revert(nil) {
			return nil, apiError{409, "there is no change waiting"}
		}
		return ok, nil
	}))
	m.HandleFunc("POST /v1/identify", s.secure(func(r *http.Request) (any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.identify = time.Now().Add(8 * time.Second)
		return ok, nil
	}))
	m.HandleFunc("POST /v1/restart", s.secure(func(r *http.Request) (any, error) {
		time.AfterFunc(time.Second, func() {
			if err := s.p.Restart(); err != nil {
				log.Printf("restart: %v", err)
			}
		})
		return ok, nil
	}))
	m.HandleFunc("POST /v1/setup/finish", s.secure(s.finish))
	m.HandleFunc("GET /v1/ble/devices", s.secure(s.scanBLE))
	return headers(m)
}

var ok = map[string]bool{"ok": true}

func headers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func handle(f func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := f(r)
		if err != nil {
			var ae apiError
			if !errors.As(err, &ae) {
				log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
				ae = apiError{502, err.Error()}
			}
			reply(w, ae.code, map[string]string{"error": ae.msg})
			return
		}
		reply(w, 200, v)
	}
}

func bearer(r *http.Request) string {
	t, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return t
}

func (s *Server) secure(f func(*http.Request) (any, error)) http.HandlerFunc {
	return handle(func(r *http.Request) (any, error) {
		if !s.setup.Usable() {
			return nil, apiError{401, setupClosed}
		}
		// requests over Bluetooth are already authenticated by the setup key
		if r.Context().Value(trustedKey{}) == nil && !s.auth.Valid(bearer(r)) {
			return nil, apiError{401, "please sign in with the setup PIN"}
		}
		return f(r)
	})
}

func decode(r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return apiError{400, "invalid request: " + err.Error()}
	}
	return nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PIN string `json:"pin"`
	}
	if err := decode(r, &in); err != nil {
		reply(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if !s.setup.Open() {
		reply(w, 403, map[string]string{"error": setupClosed})
		return
	}
	token, wait, good := s.auth.Login(in.PIN)
	switch {
	case good:
		reply(w, 200, map[string]any{"token": token, "expiresIn": int(sessionLife.Seconds())})
	case wait > 0:
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		reply(w, 429, map[string]string{"error": "too many wrong PINs, try again in " + wait.Round(time.Second).String()})
	default:
		reply(w, 401, map[string]string{"error": "wrong PIN"})
	}
}

func (s *Server) status(r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	hw := s.p.Hardware(ctx)
	name := s.Name()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]any{"serial": s.serial, "name": name, "product": s.product.public(), "version": version, "time": time.Now().UTC().Format(time.RFC3339),
		"setup":  map[string]any{"open": s.setup.Open(), "secondsLeft": int(s.setup.Left().Seconds())},
		"config": s.cfg, "uplink": s.uplink.Status(), "hardware": hw}
	if s.pending != nil {
		out["pending"] = map[string]any{"uplink": s.pending.new.Uplink, "secondsLeft": max(0, int(time.Until(s.pending.deadline).Seconds()))}
	}
	return out, nil
}

// patchConfig changes only what is given.
func (s *Server) patchConfig(r *http.Request) (any, error) {
	var in struct {
		Name    *string           `json:"name"`
		Thread  *bool             `json:"thread"`
		Battery *bool             `json:"battery"`
		Ring    *Ring             `json:"ring"`
		Fields  map[string]string `json:"fields"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	s.busy.Lock()
	defer s.busy.Unlock()
	s.mu.Lock()
	if s.pending != nil {
		s.mu.Unlock()
		return nil, apiError{409, "confirm or cancel the connection change first"}
	}
	c := s.cfg
	s.mu.Unlock()
	c.Fields = maps.Clone(c.Fields)
	if in.Name != nil {
		c.Name = strings.TrimSpace(*in.Name)
	}
	if in.Battery != nil {
		c.Battery = *in.Battery
	}
	if in.Ring != nil {
		c.Ring = *in.Ring
	}
	for k, v := range in.Fields {
		v = strings.TrimSpace(v)
		if err := s.product.check(k, v); err != nil {
			return nil, apiError{400, err.Error()}
		}
		if c.Fields[k] = v; v == "" {
			delete(c.Fields, k)
		}
	}
	if err := c.Validate(); err != nil {
		return nil, apiError{400, err.Error()}
	}
	if in.Thread != nil && *in.Thread != c.Thread {
		c.Thread = *in.Thread
		if err := s.p.SetThread(r.Context(), c.Thread); err != nil {
			return nil, err
		}
	}
	if err := s.store.Save(c); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cfg = c
	if in.Ring != nil {
		s.preview = time.Now().Add(4 * time.Second)
	}
	s.mu.Unlock()
	return c, nil
}

// Config returns the current configuration.
func (s *Server) Config() Config { s.mu.Lock(); defer s.mu.Unlock(); return s.cfg }

// Name is what people see: the chosen name or the end of the serial number.
func (s *Server) Name() string {
	if n := s.Config().Name; n != "" {
		return n
	}
	return "Gateway " + s.serial[max(0, len(s.serial)-6):]
}

func (s *Server) setUplink(r *http.Request) (any, error) {
	var in struct {
		Mode string `json:"mode"`
		WiFi *struct {
			SSID     string `json:"ssid"`
			Password string `json:"password"`
		} `json:"wifi"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	s.busy.Lock()
	defer s.busy.Unlock()
	s.mu.Lock()
	old, waiting := s.cfg, s.pending != nil
	s.mu.Unlock()
	if waiting {
		return nil, apiError{409, "confirm or cancel the current change first"}
	}
	c := old
	c.Uplink = in.Mode
	if err := c.Validate(); err != nil {
		return nil, apiError{400, err.Error()}
	}
	pc := &pendingChange{old: old, new: c}
	if in.Mode == "wifi" {
		if in.WiFi == nil && old.Uplink != "wifi" {
			return nil, apiError{400, "Wi-Fi name and password are required"}
		}
		if in.WiFi != nil {
			if n := len(in.WiFi.SSID); n < 1 || n > 32 {
				return nil, apiError{400, "the Wi-Fi name must be 1 to 32 characters"}
			}
			if n := len(in.WiFi.Password); n != 0 && (n < 8 || n > 63) && !rawKey.MatchString(in.WiFi.Password) {
				return nil, apiError{400, "the Wi-Fi password must be 8 to 63 characters"}
			}
			// NetworkManager's own rollback is a little later, in case this daemon dies.
			ch, err := s.p.JoinWiFi(r.Context(), in.WiFi.SSID, in.WiFi.Password, s.rollback+45*time.Second)
			if err != nil {
				return nil, apiError{422, err.Error()}
			}
			pc.wifi = ch
		}
	}
	s.uplink.SetMode(c.Uplink)
	s.mu.Lock()
	pc.deadline = time.Now().Add(s.rollback)
	s.pending = pc
	pc.timer = time.AfterFunc(s.rollback, func() {
		s.busy.Lock()
		defer s.busy.Unlock()
		if s.revert(pc) {
			log.Print("uplink change was not confirmed, went back")
		}
	})
	s.mu.Unlock()
	return map[string]any{"pending": true, "confirmWithin": int(s.rollback.Seconds())}, nil
}

// revert undoes the pending change; only limits it to one specific change. Caller holds busy.
func (s *Server) revert(only *pendingChange) bool {
	s.mu.Lock()
	pc := s.pending
	if pc == nil || (only != nil && pc != only) {
		s.mu.Unlock()
		return false
	}
	s.pending = nil
	s.mu.Unlock()
	pc.timer.Stop()
	if pc.wifi != nil {
		if err := pc.wifi.Rollback(); err != nil {
			log.Printf("wifi rollback: %v", err)
		}
	}
	s.uplink.SetMode(pc.old.Uplink)
	return true
}

func (s *Server) confirmUplink(r *http.Request) (any, error) {
	s.busy.Lock()
	defer s.busy.Unlock()
	s.mu.Lock()
	pc := s.pending
	s.mu.Unlock()
	if pc == nil {
		return nil, apiError{409, "there is no change waiting; it may have been undone already"}
	}
	if pc.wifi != nil {
		if err := pc.wifi.Commit(); err != nil {
			s.revert(pc)
			return nil, err
		}
	}
	if err := s.store.Save(pc.new); err != nil {
		return nil, err
	}
	s.mu.Lock()
	pc.timer.Stop()
	s.pending = nil
	s.cfg = pc.new
	s.success = time.Now().Add(5 * time.Second)
	s.mu.Unlock()
	if pc.new.Uplink != "wifi" && pc.old.Uplink == "wifi" {
		if err := s.p.ForgetWiFi(); err != nil {
			log.Printf("forget wifi: %v", err)
		}
	}
	return pc.new, nil
}

const setupClosed = "Setup is closed. Unplug the gateway, plug it back in and try again within 5 minutes."

// finish ends setup until the next power-on.
func (s *Server) finish(r *http.Request) (any, error) {
	s.busy.Lock()
	defer s.busy.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil {
		return nil, apiError{409, "confirm or cancel the connection change first"}
	}
	time.AfterFunc(500*time.Millisecond, s.setup.Finish)
	return ok, nil
}

// ring picks what the LED ring shows.
func (s *Server) ring(linked bool, up time.Duration) ringMode {
	s.mu.Lock()
	identify, success, preview := time.Now().Before(s.identify), time.Now().Before(s.success), time.Now().Before(s.preview)
	s.mu.Unlock()
	switch {
	case identify:
		return ringIdentify
	case success:
		return ringSuccess
	case preview:
		return ringOnline
	case linked:
		return ringLinked
	case s.setup.Open():
		return ringSetup
	case s.uplink.Status().Online:
		return ringOnline
	case up < 2*time.Minute:
		return ringStarting
	}
	return ringOffline
}

func (s *Server) scanBLE(r *http.Request) (any, error) {
	if !s.scan.TryLock() {
		return nil, apiError{409, "a scan is already running"}
	}
	defer s.scan.Unlock()
	return s.p.ScanBLE(r.Context(), 8*time.Second)
}
