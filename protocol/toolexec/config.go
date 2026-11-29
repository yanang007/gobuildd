package toolexec

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ImportConfig holds the two directive types accepted by compile's -importcfg.
// Only PackageFile values name files that must be staged.
type ImportConfig struct {
	ImportMap   map[string]string
	PackageFile map[string]string
}

// ParseImportConfig applies the compiler's directive and first-equals rules.
// As in compile, the last assignment to each key wins.
func ParseImportConfig(data []byte) (ImportConfig, error) {
	cfg := ImportConfig{ImportMap: make(map[string]string), PackageFile: make(map[string]string)}
	var lineNumber int
	for line := range strings.SplitSeq(string(data), "\n") {
		lineNumber++
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		verb, args, _ := strings.Cut(line, " ")
		key, value, ok := strings.Cut(strings.TrimSpace(args), "=")
		if !ok || key == "" || value == "" {
			return ImportConfig{}, fmt.Errorf("importcfg line %d: invalid %s entry", lineNumber, verb)
		}
		switch verb {
		case "importmap":
			cfg.ImportMap[key] = value
		case "packagefile":
			cfg.PackageFile[key] = value
		default:
			return ImportConfig{}, fmt.Errorf("importcfg line %d: unknown directive %q", lineNumber, verb)
		}
	}
	return cfg, nil
}

// Marshal writes an equivalent importcfg in deterministic order.
func (c ImportConfig) Marshal() ([]byte, error) {
	var b strings.Builder
	for _, group := range []struct {
		verb    string
		entries map[string]string
	}{{"importmap", c.ImportMap}, {"packagefile", c.PackageFile}} {
		for _, key := range slices.Sorted(maps.Keys(group.entries)) {
			value := group.entries[key]
			if key == "" || value == "" || strings.ContainsAny(key, "=\r\n") || strings.ContainsAny(value, "\r\n") {
				return nil, fmt.Errorf("invalid %s entry for %q", group.verb, key)
			}
			fmt.Fprintf(&b, "%s %s=%s\n", group.verb, key, value)
		}
	}
	return []byte(b.String()), nil
}

// EmbedConfig contains the compiler's pattern matches and mapping from logical
// names to files on disk. Only the values in Files are staging inputs.
type EmbedConfig struct {
	Patterns map[string][]string
	Files    map[string]string
}

// ParseEmbedConfig rejects unknown fields so a new input-bearing field cannot
// silently disappear during rewriting.
func ParseEmbedConfig(data []byte) (EmbedConfig, error) {
	var cfg EmbedConfig
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return EmbedConfig{}, fmt.Errorf("embedcfg: %w", err)
	}
	if len(bytes.Trim(data[decoder.InputOffset():], " \t\r\n")) != 0 {
		return EmbedConfig{}, fmt.Errorf("embedcfg: trailing data")
	}
	if err := cfg.validate(); err != nil {
		return EmbedConfig{}, err
	}
	return cfg, nil
}

// Marshal encodes a rewritten -embedcfg.
func (c EmbedConfig) Marshal() ([]byte, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(c)
}

func (c EmbedConfig) validate() error {
	if c.Patterns == nil || c.Files == nil {
		return fmt.Errorf("embedcfg: missing Patterns or Files")
	}
	return nil
}
