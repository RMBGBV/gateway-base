package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// Certificate loads this unit's own certificate, creating it on first boot.
// Apps should pin the fingerprint, which belongs on the label's QR code.
func (s Store) Certificate(serial string) (tls.Certificate, string, error) {
	p := filepath.Join(s.dir, "tls.pem")
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		b, err = newCertificate(serial)
		if err == nil {
			err = writeAtomic(p, b)
		}
	}
	if err != nil {
		return tls.Certificate{}, "", err
	}
	c, err := tls.X509KeyPair(b, b)
	if err != nil {
		return c, "", err
	}
	h := sha256.Sum256(c.Certificate[0])
	return c, hex.EncodeToString(h[:]), nil
}

func newCertificate(serial string) ([]byte, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	t := &x509.Certificate{SerialNumber: n, Subject: pkix.Name{CommonName: "gateway " + serial},
		DNSNames: []string{"gateway.local"},
		// fixed start: the clock may be wrong on first boot
		NotBefore: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), NotAfter: time.Date(2045, 1, 1, 0, 0, 0, 0, time.UTC),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	if err != nil {
		return nil, err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil, err
	}
	return append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})...), nil
}
