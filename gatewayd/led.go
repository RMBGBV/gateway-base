package main

import (
	"math"
	"time"
)

// The ring has six RGB lights.
type ringFrame [6][3]byte

type ringMode int

const (
	ringStarting ringMode = iota // white, breathing
	ringSetup                    // blue, breathing: ready for the app
	ringLinked                   // blue: the app is connected
	ringIdentify                 // white light running round
	ringSuccess                  // bright green: the new connection works
	ringOnline                   // the chosen colour
	ringOffline                  // amber, slow
)

const ringMax = 21 // the brightest level the vendor's own tool uses

// ringColors can be chosen for when all is well. Blue, amber and bright green have fixed meanings.
var ringColors = map[string][3]float64{"green": {0, 1, 0}, "white": {1, 1, 1}, "purple": {1, 0, 1}, "teal": {0, 1, .6}, "pink": {1, .15, .4}}

func ringAt(m ringMode, t time.Duration, idle Ring) (f ringFrame) {
	fill := func(r, g, b float64) {
		for i := range f {
			f[i] = [3]byte{byte(r + .5), byte(g + .5), byte(b + .5)}
		}
	}
	wave := func(period float64) float64 { return (1 - math.Cos(2*math.Pi*t.Seconds()/period)) / 2 }
	switch m {
	case ringStarting:
		v := 1 + 5*wave(3)
		fill(v, v, v)
	case ringSetup:
		fill(0, 0, 1+(ringMax-1)*wave(3))
	case ringLinked:
		fill(0, 0, 10)
	case ringIdentify:
		head := int(t/(90*time.Millisecond)) % 6
		for k, v := range []byte{ringMax, 6, 1} {
			f[(head-k+6)%6] = [3]byte{v, v, v}
		}
	case ringSuccess:
		fill(0, ringMax, 0)
	case ringOnline:
		c, v := ringColors[idle.Color], []float64{0, 2, 7, 16}[idle.Brightness]
		fill(c[0]*v, c[1]*v, c[2]*v)
	case ringOffline:
		v := wave(4)
		fill(8*v, 3*v, 0)
	}
	return f
}
