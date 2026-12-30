package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

type Config struct {
	Name    string            `json:"name"`    // shown in the app; empty: Gateway and the end of the serial number
	Uplink  string            `json:"uplink"`  // "lte", "wifi" or "ethernet"
	Thread  bool              `json:"thread"`  // act as Thread border router
	Battery bool              `json:"battery"` // charge it, and keep running when unplugged
	Ring    Ring              `json:"ring"`
	Fields  map[string]string `json:"fields"` // settings of the product
}

// Ring is how the LED ring looks when all is well. Other states have fixed colours.
type Ring struct {
	Color      string `json:"color"`
	Brightness int    `json:"brightness"` // 0 (off) to 3
}

func baseConfig() Config {
	return Config{Uplink: "lte", Ring: Ring{"green", 1}, Fields: map[string]string{}}
}

var macPattern = regexp.MustCompile(`^([0-9A-F]{2}:){5}[0-9A-F]{2}$`)

func (c Config) Validate() error {
	// it has to fit in a Bluetooth advertisement
	if len(c.Name) > 24 || strings.TrimSpace(c.Name) != c.Name || strings.ContainsFunc(c.Name, unicode.IsControl) {
		return errors.New("the name can have at most 24 characters")
	}
	if _, ok := uplinkOrder[c.Uplink]; !ok {
		return errors.New(`uplink must be "lte", "wifi" or "ethernet"`)
	}
	if _, ok := ringColors[c.Ring.Color]; !ok {
		return errors.New("unknown ring colour")
	}
	if c.Ring.Brightness < 0 || c.Ring.Brightness > 3 {
		return errors.New("ring brightness must be 0 to 3")
	}
	return nil
}

type Store struct{ dir string }

// Load reads the saved configuration on top of the defaults in c.
func (s Store) Load(c Config) (Config, error) {
	b, err := os.ReadFile(filepath.Join(s.dir, "config.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("config.json: %w", err)
	}
	if c.Fields == nil {
		c.Fields = map[string]string{}
	}
	return c, c.Validate()
}

func (s Store) Save(c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, "config.json"), b)
}

// writeAtomic survives power loss: the old or the new file is always complete.
func writeAtomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// SetupPIN returns this unit's PIN, creating it on first boot. It goes on the unit's label.
func (s Store) SetupPIN() (string, error) {
	p := filepath.Join(s.dir, "setup-pin")
	b, err := os.ReadFile(p)
	if err == nil {
		if pin := strings.TrimSpace(string(b)); len(pin) >= 8 {
			return pin, nil
		}
		return "", errors.New("setup-pin is too short")
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	n, err := rand.Int(rand.Reader, big.NewInt(100_000_000))
	if err != nil {
		return "", err
	}
	pin := fmt.Sprintf("%08d", n)
	return pin, writeAtomic(p, []byte(pin+"\n"))
}
