// gatewayd sets up the gateway and keeps it connected. It knows nothing about the products built on it.
package main

import (
	"context"
	"crypto/tls"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	listen := flag.String("listen", ":8443", "HTTPS address")
	data := flag.String("data", "/var/lib/gatewayd", "state directory")
	demo := flag.Bool("demo", false, "simulate the hardware; PIN 12345678, plain HTTP on localhost")
	window := flag.Duration("setup-window", 5*time.Minute, "how long after power-on setup is possible")
	productFile := flag.String("product", "/etc/gateway/product.json", "what this product adds to the base")
	check := flag.Bool("check-product", false, "only check the product file")
	flag.Parse()
	log.SetFlags(0)
	if *check {
		p, err := loadProduct(*productFile)
		must(err)
		if p.ID == "" {
			log.Fatalf("%s: missing, or without an id", *productFile)
		}
		log.Printf("%s: ok, %s with %d settings", *productFile, p.Name, len(p.Fields))
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store := Store{*data}
	var p Platform
	pin, serial := "12345678", "DEMO"
	if *demo {
		dir, err := os.MkdirTemp("", "gatewayd-demo-")
		must(err)
		defer os.RemoveAll(dir)
		store = Store{dir}
		p = newFake()
	} else {
		must(os.MkdirAll(*data, 0o700))
		var err error
		p, err = newPlatform()
		must(err)
		pin, err = store.SetupPIN()
		must(err)
		serial = readSerial()
	}
	product, err := loadProduct(*productFile)
	if err != nil {
		log.Printf("product: %v", err) // the gateway must stay reachable for repair
	}
	start, err := product.start()
	must(err)
	cfg, err := store.Load(start)
	must(err)
	up := NewUplink(p, cfg.Uplink)
	go up.Run(ctx)
	s := &Server{p: p, store: store, auth: NewAuth(pin), uplink: up, serial: serial, product: product, cfg: cfg, rollback: time.Minute}
	if *demo {
		s.setup = NewSetup(time.Hour, 0)
		go demoLink(s)
	} else {
		s.setup = NewSetup(*window, uptime())
		linked := func() bool { return false }
		if key, err := store.SetupKey(); err != nil {
			log.Printf("bluetooth setup is off: %v", err)
		} else if ble, err := newPeripheral(key, s.Handler(), s.setup, s.Name); err != nil {
			log.Printf("bluetooth setup is off: %v", err)
		} else {
			linked = ble.Linked
			go ble.Run(ctx)
		}
		started, at := uptime(), time.Now()
		go runRing(ctx, func() (ringMode, Ring) { return s.ring(linked(), started+time.Since(at)), s.Config().Ring })
		go runBattery(ctx, func() bool { return s.Config().Battery }, s.setup.Reopen)
	}
	if !*demo {
		go func() { // the Thread service may start after us
			for i := 0; i < 24 && ctx.Err() == nil; i++ {
				if err := p.SetThread(ctx, s.Config().Thread); err == nil {
					return
				}
				time.Sleep(5 * time.Second)
			}
			log.Print("could not apply the Thread profile at start")
		}()
	}
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 75 * time.Second, IdleTimeout: time.Minute}
	if *demo {
		*listen = "127.0.0.1:8088"
		srv.Handler = demoCORS(srv.Handler)
	}
	ln, err := net.Listen("tcp", *listen)
	must(err)
	if !*demo {
		cert, fp, err := store.Certificate(serial)
		must(err)
		log.Printf("certificate SHA-256 %s", fp)
		ln = tls.NewListener(localOnly{ln}, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}})
	}
	go func() { <-ctx.Done(); srv.Close() }()
	log.Printf("gatewayd %s listening on %s", version, *listen)
	if err := srv.Serve(ln); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func demoCORS(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// localOnly refuses connections that arrive over LTE or Thread, in addition to the firewall.
type localOnly struct{ net.Listener }

func (l localOnly) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if allowedLocal(c.LocalAddr()) {
			return c, nil
		}
		c.Close()
	}
}

func allowedLocal(a net.Addr) bool {
	t, ok := a.(*net.TCPAddr)
	if !ok {
		return false
	}
	if t.IP.IsLoopback() {
		return true
	}
	for _, name := range []string{"eth0", "wlan0", "wlan1"} {
		i, err := net.InterfaceByName(name)
		if err != nil {
			continue
		}
		addrs, _ := i.Addrs()
		for _, x := range addrs {
			if n, ok := x.(*net.IPNet); ok && n.IP.Equal(t.IP) && (t.Zone == "" || t.Zone == name) {
				return true
			}
		}
	}
	return false
}

// demoLink offers the Bluetooth protocol on a local TCP port, each packet with a
// two-byte length in front, so the app can be developed without a gateway.
func demoLink(s *Server) {
	ln, err := net.Listen("tcp", "127.0.0.1:8089")
	must(err)
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			l := NewLink(make([]byte, 32), s.Handler(), s.setup, func() int { return 182 }, func(p []byte) {
				c.Write(append([]byte{byte(len(p) >> 8), byte(len(p))}, p...))
			})
			defer l.Close()
			for {
				var n [2]byte
				if _, err := io.ReadFull(c, n[:]); err != nil {
					return
				}
				p := make([]byte, int(n[0])<<8|int(n[1]))
				if _, err := io.ReadFull(c, p); err != nil {
					return
				}
				if err := l.Receive(p); err != nil {
					log.Printf("demo link: %v", err)
				}
			}
		}()
	}
}
