//go:build !linux

package main

import (
	"context"
	"errors"
	"net/http"
)

func newPlatform() (Platform, error) {
	return nil, errors.New("only runs on the gateway; use -demo here")
}
func readSerial() string { return "" }

func runRing(context.Context, func() (ringMode, Ring)) {}

func runBattery(context.Context, func() bool, func()) {}

type blePeripheral struct{}

func newPeripheral([]byte, http.Handler, *Setup, func() string) (*blePeripheral, error) {
	return nil, errors.New("only on the gateway")
}
func (*blePeripheral) Run(context.Context) {}
func (*blePeripheral) Linked() bool        { return false }
