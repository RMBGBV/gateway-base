package main

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const gauge = "/sys/class/power_supply/bq27546-0/"

func gaugeRead(f string) string {
	b, _ := os.ReadFile(gauge + f)
	return strings.TrimSpace(string(b))
}

// charger is the BQ25895 on the internal bus.
type charger struct{ f *os.File }

func openCharger() (charger, error) {
	f, err := os.OpenFile("/dev/i2c-0", os.O_RDWR, 0)
	if err != nil {
		return charger{}, err
	}
	if err := unix.IoctlSetInt(int(f.Fd()), 0x0703, 0x6a); err != nil { // I2C_SLAVE
		f.Close()
		return charger{}, err
	}
	return charger{f}, nil
}

func (c charger) access(write bool, reg byte, v *byte) error {
	var data [34]byte // union i2c_smbus_data
	data[0] = *v
	a := struct {
		read, reg byte
		size      uint32
		data      unsafe.Pointer
	}{1, reg, 2, unsafe.Pointer(&data)} // 2: byte data
	if write {
		a.read = 0
	}
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, c.f.Fd(), 0x0720, uintptr(unsafe.Pointer(&a))); e != 0 {
		return e
	}
	*v = data[0]
	return nil
}

func (c charger) get(reg byte) (v byte, err error) { err = c.access(false, reg, &v); return }

func (c charger) set(reg, v byte) error { return c.access(true, reg, &v) }

func pluggedIn(c charger) (bool, error) {
	v, err := c.get(0x0b)
	return v&0x04 != 0, err
}

func readBattery(c charger) (batteryState, error) {
	p, err := pluggedIn(c)
	pct, e1 := strconv.Atoi(gaugeRead("capacity"))
	t, e2 := strconv.Atoi(gaugeRead("temp"))
	return batteryState{pluggedIn: p, percent: pct, temp: t, known: e1 == nil && e2 == nil}, err
}

// runBattery replaces the vendor's battery_protector.sh. That stopped charging only once when the
// battery was hot, but the charger's watchdog turns charging on again after 40 seconds.
func runBattery(ctx context.Context, enabled func() bool, onPlugIn func()) {
	c, err := openCharger()
	if err != nil {
		log.Printf("battery: %v", err)
		return
	}
	defer c.f.Close()
	charging, wasIn, said := true, true, ""
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		s, err := readBattery(c)
		var r3, r9 byte
		if err == nil {
			r3, err = c.get(chargerReg3)
		}
		if err == nil {
			r9, err = c.get(chargerR9)
		}
		if err == nil {
			w3, w9, charge := chargerWants(enabled(), charging, s, r3, r9)
			if charge != charging && enabled() {
				log.Printf("battery: charging allowed: %v at %.1f C", charge, float64(s.temp)/10)
			}
			charging = charge
			if w9 != r9 {
				log.Printf("battery: connected: %v (%d%%, plugged in: %v)", w9&batteryOff == 0, s.percent, s.pluggedIn)
				if !s.pluggedIn {
					unix.Sync()
				}
				err = c.set(chargerR9, w9)
			}
			if err == nil && w3 != r3 {
				err = c.set(chargerReg3, w3)
			}
			if s.pluggedIn && !wasIn {
				log.Print("plugged in")
				onPlugIn()
			}
			wasIn = s.pluggedIn
		}
		if err != nil && err.Error() != said {
			said = err.Error()
			log.Printf("battery: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func battery() Battery {
	if gaugeRead("present") != "1" {
		return Battery{}
	}
	b := Battery{Present: true, Status: gaugeRead("status"), PluggedIn: true}
	b.Percent, _ = strconv.Atoi(gaugeRead("capacity"))
	t, _ := strconv.Atoi(gaugeRead("temp"))
	b.Temperature = float64(t) / 10
	if c, err := openCharger(); err == nil {
		defer c.f.Close()
		if p, err := pluggedIn(c); err == nil {
			b.PluggedIn = p
		}
	}
	return b
}
