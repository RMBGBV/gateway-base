package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	dbusprop "github.com/godbus/dbus/v5/prop"
)

const (
	bleService = "7a1e0001-5c5b-4b0e-9f3a-2f6d8c1b0a10"
	bleWrite   = "7a1e0002-5c5b-4b0e-9f3a-2f6d8c1b0a10"
	bleNotify  = "7a1e0003-5c5b-4b0e-9f3a-2f6d8c1b0a10"

	bleRoot  = dbus.ObjectPath("/io/rmbg/gateway")
	bleAdv   = bleRoot + "/adv"
	bleFlush = bleRoot + "/flush"
	bleSvc   = bleRoot + "/service0"
	bleRx    = bleSvc + "/char0"
	bleTx    = bleSvc + "/char1"
	charFace = "org.bluez.GattCharacteristic1"
)

// blePeripheral lets one phone at a time configure the gateway while setup is open.
type blePeripheral struct {
	bus     *dbus.Conn
	psk     []byte
	handler http.Handler
	setup   *Setup
	name    func() string
	advProp *dbusprop.Properties

	mu     sync.Mutex
	link   *Link
	device dbus.ObjectPath
	seen   time.Time
	mtu    int
}

type objectManager struct{ objects objects }

func (o objectManager) GetManagedObjects() (objects, *dbus.Error) { return o.objects, nil }

type rxChar struct{ p *blePeripheral }

func (c rxChar) WriteValue(v []byte, opt map[string]dbus.Variant) *dbus.Error {
	return c.p.receive(v, opt)
}
func (c rxChar) ReadValue(map[string]dbus.Variant) ([]byte, *dbus.Error) { return nil, nil }

type txChar struct{}

func (txChar) StartNotify() *dbus.Error                                { return nil }
func (txChar) StopNotify() *dbus.Error                                 { return nil }
func (txChar) ReadValue(map[string]dbus.Variant) ([]byte, *dbus.Error) { return nil, nil }

type advert struct{}

func (advert) Release() *dbus.Error { return nil }

func newPeripheral(psk []byte, h http.Handler, s *Setup, name func() string) (*blePeripheral, error) {
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	p := &blePeripheral{bus: bus, psk: psk, handler: h, setup: s, name: name}
	v := dbus.MakeVariant
	char := func(uuid string, flags ...string) map[string]map[string]dbus.Variant {
		return map[string]map[string]dbus.Variant{charFace: {"UUID": v(uuid), "Service": v(bleSvc), "Flags": v(flags)}}
	}
	om := objectManager{objects{
		bleSvc: {"org.bluez.GattService1": {"UUID": v(bleService), "Primary": v(true)}},
		bleRx:  char(bleWrite, "write", "write-without-response"),
		bleTx:  char(bleNotify, "notify"),
	}}
	for _, e := range []struct {
		obj  any
		path dbus.ObjectPath
		face string
	}{{om, bleRoot, "org.freedesktop.DBus.ObjectManager"}, {rxChar{p}, bleRx, charFace}, {txChar{}, bleTx, charFace}, {advert{}, bleAdv, "org.bluez.LEAdvertisement1"}, {advert{}, bleFlush, "org.bluez.LEAdvertisement1"}} {
		if err := bus.Export(e.obj, e.path, e.face); err != nil {
			return nil, err
		}
	}
	for path, x := range map[dbus.ObjectPath][2]string{bleAdv: {bleService, name()}, bleFlush: {bleNotify, "-"}} {
		ps, err := dbusprop.Export(bus, path, dbusprop.Map{"org.bluez.LEAdvertisement1": {
			"Type": {Value: "peripheral"}, "ServiceUUIDs": {Value: []string{x[0]}}, "LocalName": {Value: x[1]}}})
		if err != nil {
			return nil, err
		}
		if path == bleAdv {
			p.advProp = ps
		}
	}
	return p, nil
}

func (p *blePeripheral) receive(v []byte, opt map[string]dbus.Variant) *dbus.Error {
	dev := get[dbus.ObjectPath](opt, "device")
	p.mu.Lock()
	if p.link != nil && dev != p.device {
		if p.link.Trusted() || time.Since(p.seen) < 10*time.Second {
			p.mu.Unlock()
			return dbus.NewError("org.bluez.Error.NotPermitted", []any{"in use"})
		}
		p.link.Close()
		p.link = nil
	}
	if p.link == nil {
		p.device, p.mtu = dev, 23
		p.link = NewLink(p.psk, p.handler, p.setup, p.packetSize, p.notify)
	}
	if m := get[uint16](opt, "mtu"); m >= 23 {
		p.mtu = int(m)
	}
	p.seen = time.Now()
	l := p.link
	p.mu.Unlock()
	if err := l.Receive(v); err != nil {
		log.Printf("bluetooth setup: %v", err)
		return dbus.NewError("org.bluez.Error.Failed", []any{err.Error()})
	}
	return nil
}

// packetSize stays within one radio packet: longer notifications left the gateway but did not arrive.
func (p *blePeripheral) packetSize() int { p.mu.Lock(); defer p.mu.Unlock(); return min(p.mtu-3, 244) }

func (p *blePeripheral) notify(b []byte) {
	p.bus.Emit(bleTx, "org.freedesktop.DBus.Properties.PropertiesChanged", charFace, map[string]dbus.Variant{"Value": dbus.MakeVariant(b)}, []string{})
}

// Linked reports whether the staff app is connected.
func (p *blePeripheral) Linked() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.link != nil && p.link.Trusted()
}

func (p *blePeripheral) drop(why string) {
	p.mu.Lock()
	l, d := p.link, p.device
	p.link = nil
	p.mu.Unlock()
	if l == nil {
		return
	}
	l.Close()
	log.Printf("bluetooth setup: session ended (%s)", why)
	if d != "" {
		p.bus.Object(bzDest, d).Call(bzDest+".Device1.Disconnect", 0)
	}
}

// advertise works around kernel 5.10: it does not send advertising data to the chip when
// the data equals the last it sent, although removing an advertisement erased it there.
// The gateway would then be invisible, so different data goes first.
func (p *blePeripheral) advertise(ctx context.Context, a dbus.BusObject) error {
	const m = bzDest + ".LEAdvertisingManager1."
	// 100 to 150 ms instead of 1.28 s, so the app finds us quickly. Only the kernel can set this here.
	for _, x := range [][2]string{{"min", "160"}, {"max", "240"}} {
		if err := os.WriteFile("/sys/kernel/debug/bluetooth/hci0/adv_"+x[0]+"_interval", []byte(x[1]), 0); err != nil {
			log.Printf("bluetooth setup: advertising stays slow: %v", err)
		}
	}
	if err := a.CallWithContext(ctx, m+"RegisterAdvertisement", 0, bleFlush, map[string]dbus.Variant{}).Err; err != nil {
		return err
	}
	if err := a.Call(m+"UnregisterAdvertisement", 0, bleFlush).Err; err != nil {
		return err
	}
	p.advProp.SetMust("org.bluez.LEAdvertisement1", "LocalName", p.name())
	return a.CallWithContext(ctx, m+"RegisterAdvertisement", 0, bleAdv, map[string]dbus.Variant{}).Err
}

// Run advertises while setup is open and nobody is connected.
func (p *blePeripheral) Run(ctx context.Context) {
	defer p.bus.Close()
	sig := make(chan *dbus.Signal, 32)
	p.bus.Signal(sig)
	p.bus.AddMatchSignal(dbus.WithMatchSender(bzDest), dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchArg(0, bzDest+".Device1"))
	p.bus.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, bzDest))
	a := p.bus.Object(bzDest, bzPath)
	app, adv, said := false, false, ""
	opened := false
	var since time.Time // when we last started advertising
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		if !p.setup.Usable() {
			time.Sleep(500 * time.Millisecond) // let the last answer leave
			p.drop("setup is over")
		}
		p.mu.Lock()
		busy := p.link != nil
		p.mu.Unlock()
		wantApp, wantAdv := p.setup.Open() || busy, p.setup.Open() && !busy
		var err error
		if wantApp && !app {
			a.Call("org.freedesktop.DBus.Properties.Set", 0, bzDest+".Adapter1", "Pairable", dbus.MakeVariant(false))
			err = a.CallWithContext(ctx, bzDest+".GattManager1.RegisterApplication", 0, bleRoot, map[string]dbus.Variant{}).Err
			app = err == nil
		}
		// A connection stops the advertisement in the chip and it does not come back by itself.
		// Starting again now and then also covers a missed disconnect.
		if adv && (!wantAdv || time.Since(since) > 30*time.Second) {
			a.Call(bzDest+".LEAdvertisingManager1.UnregisterAdvertisement", 0, bleAdv)
			adv = false
		}
		if wantAdv && app && !adv {
			err = p.advertise(ctx, a)
			if adv = err == nil; adv {
				if !opened {
					log.Printf("bluetooth setup: open for %s", p.setup.Left().Round(time.Second))
				}
				opened, since, said = true, time.Now(), ""
			}
		}
		if !wantApp && app {
			a.Call(bzDest+".GattManager1.UnregisterApplication", 0, bleRoot)
			app, opened = false, false
			log.Print("bluetooth setup: closed")
		}
		if err != nil && err.Error() != said {
			said = err.Error()
			log.Printf("bluetooth setup: waiting for Bluetooth: %v", err)
		}
		select {
		case <-ctx.Done():
			p.drop("stopping")
			return
		case <-t.C:
		case s := <-sig:
			if s == nil {
				return
			}
			if strings.HasSuffix(s.Name, "NameOwnerChanged") {
				if len(s.Body) == 3 && s.Body[2] == "" { // Bluetooth stopped, register again when it is back
					app, adv = false, false
					p.drop("bluetooth stopped")
				}
				continue
			}
			if len(s.Body) < 2 {
				continue
			}
			ch, _ := s.Body[1].(map[string]dbus.Variant)
			if c, ok := ch["Connected"]; !ok || c.Value() != false {
				continue
			}
			p.mu.Lock()
			ours := s.Path == p.device
			p.mu.Unlock()
			if ours {
				p.drop("phone disconnected")
			}
			since = time.Time{}
		}
	}
}
