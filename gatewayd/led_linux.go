package main

import (
	"context"
	"log"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// Register of each light's red, green and blue, from the vendor's dsled tool.
var ringRegs = [6][3]byte{{0x04, 0x02, 0x03}, {0x07, 0x05, 0x06}, {0x0a, 0x08, 0x09}, {0x0b, 0x0d, 0x0c}, {0x11, 0x13, 0x12}, {0x0e, 0x10, 0x0f}}

func runRing(ctx context.Context, mode func() (ringMode, Ring)) {
	f, err := os.OpenFile("/dev/i2c-0", os.O_RDWR, 0)
	if err == nil {
		defer f.Close()
		err = unix.IoctlSetInt(int(f.Fd()), 0x0703, 0x23) // I2C_SLAVE
	}
	if err != nil {
		log.Printf("LED ring: %v", err)
		return
	}
	var shown ringFrame
	fresh, warned := true, false
	last, since := ringMode(-1), time.Now()
	t := time.NewTicker(45 * time.Millisecond)
	defer t.Stop()
	for {
		m, idle := mode()
		if m != last {
			last, since = m, time.Now()
		}
		want := ringAt(last, time.Since(since), idle)
		err = nil
		if fresh {
			_, err = f.Write([]byte{0x00, 0x00})
			if err == nil {
				_, err = f.Write([]byte{0x01, 0x3f})
			}
		}
		for i := range want {
			for c := range want[i] {
				if err == nil && (fresh || want[i][c] != shown[i][c]) {
					_, err = f.Write([]byte{ringRegs[i][c], want[i][c]})
				}
			}
		}
		shown, fresh = want, err != nil
		if err != nil && !warned {
			log.Printf("LED ring: %v", err)
			warned = true
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
