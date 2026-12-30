package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
)

// Product is what one use case adds to the base. The base works without it.
// The app and the web page show its fields without knowing what they mean.
type Product struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Defaults json.RawMessage `json:"defaults,omitempty"` // part of Config, used until the gateway is set up
	Fields   []Field         `json:"fields"`
}

type Field struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Help     string   `json:"help,omitempty"`
	Type     string   `json:"type"` // "text", "choice" or "bleDevice"
	Pattern  string   `json:"pattern,omitempty"`
	Options  []Option `json:"options,omitempty"`
	Required bool     `json:"required,omitempty"`
}
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

var keyPattern = regexp.MustCompile(`^[a-z][A-Za-z0-9]{0,31}$`)

func loadProduct(path string) (Product, error) {
	none := Product{Fields: []Field{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return none, nil
	}
	if err != nil {
		return none, err
	}
	p := Product{Fields: []Field{}}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return none, fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	for _, f := range p.Fields {
		if !keyPattern.MatchString(f.Key) || f.Label == "" || seen[f.Key] {
			return none, fmt.Errorf("%s: field %q needs a unique key and a label", path, f.Key)
		}
		seen[f.Key] = true
		if _, err := regexp.Compile(f.Pattern); err != nil {
			return none, fmt.Errorf("%s: field %q: %w", path, f.Key, err)
		}
		if f.Type != "text" && f.Type != "bleDevice" && (f.Type != "choice" || len(f.Options) == 0) {
			return none, fmt.Errorf("%s: field %q has a wrong type or no options", path, f.Key)
		}
	}
	if _, err := p.start(); err != nil {
		return none, fmt.Errorf("%s: defaults: %w", path, err)
	}
	return p, nil
}

// start is the configuration of a gateway that nobody has set up yet.
func (p Product) start() (Config, error) {
	c := baseConfig()
	if len(p.Defaults) > 0 {
		if err := json.Unmarshal(p.Defaults, &c); err != nil {
			return c, err
		}
	}
	return c, c.Validate()
}

// check tests one value; an empty value clears the field.
func (p Product) check(key, v string) error {
	for _, f := range p.Fields {
		if f.Key != key {
			continue
		}
		if v == "" {
			return nil
		}
		good := len(v) <= 128
		switch f.Type {
		case "text":
			good = good && regexp.MustCompile(`^(?:`+f.Pattern+`)$`).MatchString(v) || good && f.Pattern == ""
		case "bleDevice":
			good = macPattern.MatchString(v)
		case "choice":
			good = false
			for _, o := range f.Options {
				good = good || o.Value == v
			}
		}
		if !good {
			return fmt.Errorf("%s is not valid", f.Label)
		}
		return nil
	}
	return fmt.Errorf("unknown setting %q", key)
}

// public is what the app needs to show the fields.
func (p Product) public() map[string]any {
	return map[string]any{"id": p.ID, "name": p.Name, "fields": p.Fields}
}
