package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/godbus/dbus/v5"
)

func (l *linuxPlatform) nm(path dbus.ObjectPath) dbus.BusObject { return l.bus.Object(nmDest, path) }

func (l *linuxPlatform) wlan(ctx context.Context) (dbus.ObjectPath, error) {
	var d dbus.ObjectPath
	if err := l.nm(nmPath).CallWithContext(ctx, nmDest+".GetDeviceByIpIface", 0, "wlan0").Store(&d); err != nil {
		return "", errors.New("Wi-Fi is not available")
	}
	return d, nil
}

func prop[T any](o dbus.BusObject, name string) T {
	var zero T
	v, err := o.GetProperty(name)
	if err != nil {
		return zero
	}
	t, _ := v.Value().(T)
	return t
}

func (l *linuxPlatform) ScanWiFi(ctx context.Context) ([]WiFiNetwork, error) {
	d, err := l.wlan(ctx)
	if err != nil {
		return nil, err
	}
	const w = nmDest + ".Device.Wireless"
	before := prop[int64](l.nm(d), w+".LastScan")
	// NetworkManager refuses scans in quick succession; the list it has is then fresh enough.
	if l.nm(d).CallWithContext(ctx, w+".RequestScan", 0, map[string]dbus.Variant{}).Err == nil {
		for i := 0; i < 24 && prop[int64](l.nm(d), w+".LastScan") == before; i++ {
			time.Sleep(500 * time.Millisecond)
		}
	}
	var aps []dbus.ObjectPath
	if err := l.nm(d).CallWithContext(ctx, w+".GetAllAccessPoints", 0).Store(&aps); err != nil {
		return nil, err
	}
	best := map[string]WiFiNetwork{}
	for _, a := range aps {
		const i = nmDest + ".AccessPoint"
		n := WiFiNetwork{SSID: string(prop[[]byte](l.nm(a), i+".Ssid")), Signal: int(prop[byte](l.nm(a), i+".Strength"))}
		n.Secured = prop[uint32](l.nm(a), i+".Flags")&1 != 0 || prop[uint32](l.nm(a), i+".RsnFlags") != 0
		if n.SSID != "" && n.Signal >= best[n.SSID].Signal {
			best[n.SSID] = n
		}
	}
	out := []WiFiNetwork{}
	for _, n := range best {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Signal > out[j].Signal })
	return out, nil
}

// clientProfiles lists the saved Wi-Fi client connections that we own.
func (l *linuxPlatform) clientProfiles() ([]dbus.ObjectPath, error) {
	var all, ours []dbus.ObjectPath
	if err := l.nm(nmPath+"/Settings").Call(nmDest+".Settings.ListConnections", 0).Store(&all); err != nil {
		return nil, err
	}
	for _, c := range all {
		s := map[string]map[string]dbus.Variant{}
		if l.nm(c).Call(nmDest+".Settings.Connection.GetSettings", 0).Store(&s) == nil && get[string](s["connection"], "id") == wifiName {
			ours = append(ours, c)
		}
	}
	return ours, nil
}

type nmChange struct {
	l          *linuxPlatform
	checkpoint dbus.ObjectPath
	conn       dbus.ObjectPath
	old        []dbus.ObjectPath
}

func (l *linuxPlatform) JoinWiFi(ctx context.Context, ssid, password string, rollback time.Duration) (WiFiChange, error) {
	d, err := l.wlan(ctx)
	if err != nil {
		return nil, err
	}
	ch := &nmChange{l: l}
	if ch.old, err = l.clientProfiles(); err != nil {
		return nil, err
	}
	// flag 2: delete new connections on rollback
	if err := l.nm(nmPath).CallWithContext(ctx, nmDest+".CheckpointCreate", 0, []dbus.ObjectPath{d}, uint32(rollback.Seconds()), uint32(2)).Store(&ch.checkpoint); err != nil {
		return nil, fmt.Errorf("could not prepare the rollback: %w", err)
	}
	v := dbus.MakeVariant
	s := map[string]map[string]dbus.Variant{
		"connection":      {"id": v(wifiName), "type": v("802-11-wireless"), "interface-name": v("wlan0"), "autoconnect": v(true), "autoconnect-retries": v(int32(0))},
		"802-11-wireless": {"ssid": v([]byte(ssid)), "mode": v("infrastructure"), "powersave": v(uint32(2)), "hidden": v(true)},
		"ipv4":            {"method": v("auto"), "route-metric": v(int64(20))},
		"ipv6":            {"method": v("auto"), "route-metric": v(int64(20))},
	}
	if password != "" {
		s["802-11-wireless-security"] = map[string]dbus.Variant{"key-mgmt": v("wpa-psk"), "psk": v(password)}
	}
	fail := func(e error) (WiFiChange, error) { ch.Rollback(); return nil, e }
	var res map[string]dbus.Variant
	// in memory until confirmed, so a power cut also goes back
	if err := l.nm(nmPath+"/Settings").CallWithContext(ctx, nmDest+".Settings.AddConnection2", 0, s, uint32(2), map[string]dbus.Variant{}).Store(&ch.conn, &res); err != nil {
		return fail(fmt.Errorf("could not save the Wi-Fi settings: %w", err))
	}
	var active dbus.ObjectPath
	if err := l.nm(nmPath).CallWithContext(ctx, nmDest+".ActivateConnection", 0, ch.conn, d, dbus.ObjectPath("/")).Store(&active); err != nil {
		return fail(fmt.Errorf("could not start Wi-Fi: %w", err))
	}
	for i := 0; i < 90; i++ {
		switch prop[uint32](l.nm(active), nmDest+".Connection.Active.State") {
		case 2:
			return ch, nil
		case 0, 4: // gone or deactivated
			if i > 2 {
				return fail(errors.New("could not join: check the Wi-Fi name and password"))
			}
		}
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
	return fail(errors.New("could not join: the Wi-Fi network did not answer in time"))
}

func (c *nmChange) Commit() error {
	if err := c.l.nm(c.conn).Call(nmDest+".Settings.Connection.Save", 0).Err; err != nil {
		return fmt.Errorf("could not save the Wi-Fi settings: %w", err)
	}
	if err := c.l.nm(nmPath).Call(nmDest+".CheckpointDestroy", 0, c.checkpoint).Err; err != nil {
		return fmt.Errorf("could not finish the change: %w", err)
	}
	for _, o := range c.old {
		c.l.nm(o).Call(nmDest+".Settings.Connection.Delete", 0)
	}
	return nil
}

func (c *nmChange) Rollback() error {
	var r map[string]uint32
	return c.l.nm(nmPath).Call(nmDest+".CheckpointRollback", 0, c.checkpoint).Store(&r)
}

func (l *linuxPlatform) ForgetWiFi() error {
	cs, err := l.clientProfiles()
	for _, c := range cs {
		err = errors.Join(err, l.nm(c).Call(nmDest+".Settings.Connection.Delete", 0).Err)
	}
	return err
}
