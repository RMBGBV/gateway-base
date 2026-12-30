package main

// Limits for charging a lithium battery, in tenths of a degree, and the charge at which
// the battery is disconnected so it is not damaged.
const (
	chargeMin, chargeMax   = 0, 450
	resumeMin, resumeMax   = 30, 400
	batteryEmpty           = 10
	chgEnable, batteryOff  = 0x10, 0x20 // bits in charger registers 3 and 9
	chargerReg3, chargerR9 = 0x03, 0x09
)

type batteryState struct {
	pluggedIn bool
	percent   int
	temp      int // tenths of a degree
	known     bool
}

// chargerWants returns what charger registers 3 and 9 should be. charging is the last decision.
func chargerWants(enabled, charging bool, s batteryState, r3, r9 byte) (byte, byte, bool) {
	lo, hi := resumeMin, resumeMax
	if charging {
		lo, hi = chargeMin, chargeMax
	}
	charge := enabled && s.known && s.temp >= lo && s.temp < hi
	r3 &^= chgEnable
	if charge {
		r3 |= chgEnable
	}
	switch {
	case s.pluggedIn && !enabled:
		r9 |= batteryOff
	case s.pluggedIn:
		r9 &^= batteryOff
	case s.known && s.percent < batteryEmpty:
		r9 |= batteryOff // nothing else powers the gateway: it stops here
	}
	return r3, r9, charge
}
