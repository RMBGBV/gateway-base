package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flynn/noise"
)

// The setup link carries API requests over Bluetooth.
//
// Packet:  1 byte (1 = last part of a message, 0 = more follow) + data.
// Message: 1 byte type + body.
// Security: Noise_NNpsk0_25519_ChaChaPoly_SHA256 with the shared setup key, new keys per session.
const (
	msgHandshake = 1
	msgData      = 2
	msgRefused   = 3 // body: reason, "key" or "closed"

	linkPrologue   = "gateway-setup/1"
	maxLinkMessage = 32 << 10
)

type linkRequest struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
}
type linkResponse struct {
	ID     int             `json:"id"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

type trustedKey struct{}

// Link is one connection from one phone.
type Link struct {
	psk     []byte
	handler http.Handler
	setup   *Setup
	send    func([]byte) // sends one packet
	mtu     func() int   // largest packet

	mu      sync.Mutex // guards buf, in
	buf     []byte
	in      *noise.CipherState
	trusted atomic.Bool // the peer has proved that it holds the session keys. No lock: the owner asks during a handshake

	out    sync.Mutex // keeps encryption order equal to sending order
	enc    *noise.CipherState
	jobs   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
}

func NewLink(psk []byte, h http.Handler, s *Setup, mtu func() int, send func([]byte)) *Link {
	ctx, cancel := context.WithCancel(context.Background())
	return &Link{psk: psk, handler: h, setup: s, send: send, mtu: mtu, jobs: make(chan struct{}, 4), ctx: ctx, cancel: cancel}
}

func (l *Link) Close() { l.cancel() }

func (l *Link) Trusted() bool { return l.trusted.Load() }

// Receive handles one packet. It must be called in the order of arrival.
func (l *Link) Receive(p []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(p) < 1 || p[0] > 1 {
		return errors.New("bad packet")
	}
	if len(l.buf)+len(p) > maxLinkMessage {
		l.buf = nil
		return errors.New("message too long")
	}
	l.buf = append(l.buf, p[1:]...)
	if p[0] == 0 {
		return nil
	}
	m := l.buf
	l.buf = nil
	if len(m) == 0 {
		return errors.New("empty message")
	}
	switch m[0] {
	case msgHandshake:
		return l.handshake(m[1:])
	case msgData:
		return l.data(m[1:])
	}
	return errors.New("unknown message")
}

func (l *Link) handshake(m []byte) error {
	if !l.setup.Open() && !(l.trusted.Load() && l.setup.Usable()) {
		l.write(msgRefused, []byte("closed"))
		return errors.New("setup is closed")
	}
	hs, err := noise.NewHandshakeState(noise.Config{
		CipherSuite: noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256),
		Pattern:     noise.HandshakeNN, Prologue: []byte(linkPrologue), PresharedKey: l.psk, PresharedKeyPlacement: 0})
	if err != nil {
		return err
	}
	if _, _, _, err = hs.ReadMessage(nil, m); err != nil {
		l.write(msgRefused, []byte("key"))
		return errors.New("wrong setup key")
	}
	reply, in, out, err := hs.WriteMessage(nil, nil)
	if err != nil {
		return err
	}
	l.in = in
	l.trusted.Store(false)
	l.out.Lock()
	defer l.out.Unlock()
	l.enc = out
	l.packets(msgHandshake, reply)
	return nil
}

func (l *Link) data(m []byte) error {
	if l.in == nil {
		return errors.New("no session")
	}
	plain, err := l.in.Decrypt(nil, nil, m)
	if err != nil {
		l.in = nil // out of step: the phone has to start again
		l.trusted.Store(false)
		return errors.New("message failed its check")
	}
	l.trusted.Store(true)
	var q linkRequest
	if err := json.Unmarshal(plain, &q); err != nil || !strings.HasPrefix(q.Path, "/v1/") {
		return errors.New("bad request")
	}
	select {
	case l.jobs <- struct{}{}:
		go func() { defer func() { <-l.jobs }(); l.serve(q) }()
	default:
		go l.respond(linkResponse{q.ID, 429, json.RawMessage(`{"error":"too many requests at once"}`)})
	}
	return nil
}

type memWriter struct {
	h    http.Header
	code int
	b    bytes.Buffer
}

func (w *memWriter) Header() http.Header { return w.h }
func (w *memWriter) WriteHeader(c int) {
	if w.code == 0 {
		w.code = c
	}
}
func (w *memWriter) Write(b []byte) (int, error) { w.WriteHeader(200); return w.b.Write(b) }

func (l *Link) serve(q linkRequest) {
	ctx, cancel := context.WithTimeout(context.WithValue(l.ctx, trustedKey{}, true), 75*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, q.Method, q.Path, bytes.NewReader(q.Body))
	if err != nil {
		l.respond(linkResponse{q.ID, 400, json.RawMessage(`{"error":"bad request"}`)})
		return
	}
	w := &memWriter{h: http.Header{}}
	l.handler.ServeHTTP(w, r)
	body := json.RawMessage(bytes.TrimSpace(w.b.Bytes()))
	if !json.Valid(body) {
		body, _ = json.Marshal(map[string]string{"error": strings.TrimSpace(w.b.String())})
	}
	l.respond(linkResponse{q.ID, w.code, body})
}

func (l *Link) respond(r linkResponse) {
	b, _ := json.Marshal(r)
	l.out.Lock()
	defer l.out.Unlock()
	if l.enc == nil || l.ctx.Err() != nil {
		return
	}
	c, err := l.enc.Encrypt(nil, nil, b)
	if err == nil {
		l.packets(msgData, c)
	}
}

func (l *Link) write(kind byte, body []byte) {
	l.out.Lock()
	defer l.out.Unlock()
	l.packets(kind, body)
}

// packets sends one message. The caller holds out.
func (l *Link) packets(kind byte, body []byte) {
	m := append([]byte{kind}, body...)
	size := max(19, l.mtu()-1)
	for len(m) > 0 {
		n := min(size, len(m))
		p := make([]byte, 1, n+1)
		if n == len(m) {
			p[0] = 1
		}
		l.send(append(p, m[:n]...))
		m = m[n:]
	}
}

// SetupKey is the same on every gateway of a product and in its app; the product's image or installer adds it.
func (s Store) SetupKey() ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(s.dir, "setup-key"))
	if err != nil {
		return nil, err
	}
	k, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(k) != 32 {
		return nil, errors.New("setup-key must be 64 hex characters")
	}
	return k, nil
}
