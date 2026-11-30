package toolexec

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// ImportcfgEntry is one entry of an importcfg file. Kind is "packagefile",
// "importmap" or "modinfo". Key and Value are the two sides of the "=".
type ImportcfgEntry struct {
	Kind  string
	Key   string
	Value string
}

// Importcfg is a parsed importcfg file. Comments and blank lines are kept in
// Comments so a rewrite keeps the header go wrote.
type Importcfg struct {
	Entries  []ImportcfgEntry
	comments []string // comment lines, in order, written back before the entries
}

// ReadImportcfg reads and parses an importcfg file.
func ReadImportcfg(path string) (Importcfg, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Importcfg{}, err
	}
	return ParseImportcfg(data)
}

// ParseImportcfg parses importcfg contents. A line is a comment when it
// starts with "#", blank when it is empty, and an entry otherwise. An entry
// has the form "<kind> <key>=<value>".
func ParseImportcfg(data []byte) (Importcfg, error) {
	var cfg Importcfg
	sc := bufio.NewScanner(bytes.NewReader(data))
	line := 0
	for sc.Scan() {
		line++
		text := sc.Text()
		trim := strings.TrimSpace(text)
		if trim == "" {
			continue
		}
		if strings.HasPrefix(trim, "#") {
			cfg.comments = append(cfg.comments, text)
			continue
		}
		kind, rest, ok := strings.Cut(trim, " ")
		if !ok {
			return Importcfg{}, fmt.Errorf("importcfg:%d: %q", line, trim)
		}
		key, value, ok := strings.Cut(rest, "=")
		if !ok || key == "" {
			return Importcfg{}, fmt.Errorf("importcfg:%d: %q", line, trim)
		}
		cfg.Entries = append(cfg.Entries, ImportcfgEntry{Kind: kind, Key: key, Value: value})
	}
	return cfg, sc.Err()
}

// Write writes the importcfg back. Comments recorded while parsing come
// first, then the entries, one per line.
func (c Importcfg) Write(path string) error {
	return os.WriteFile(path, c.Bytes(), 0o644)
}

// Bytes returns the importcfg in the format Write uses.
func (c Importcfg) Bytes() []byte {
	var b bytes.Buffer
	for _, comment := range c.comments {
		b.WriteString(comment)
		b.WriteByte('\n')
	}
	for _, e := range c.Entries {
		fmt.Fprintf(&b, "%s %s=%s\n", e.Kind, e.Key, e.Value)
	}
	return b.Bytes()
}

// Embedcfg is a parsed embedcfg file: the patterns and the files they embed.
type Embedcfg struct {
	Patterns map[string][]string // //go:embed pattern -> the files it matched
	Files    map[string]string   // embedded file name -> path on disk
}

// ReadEmbedcfg reads and parses an embedcfg file.
func ReadEmbedcfg(path string) (Embedcfg, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Embedcfg{}, err
	}
	return ParseEmbedcfg(data)
}

// ParseEmbedcfg parses embedcfg contents, which are JSON with "Patterns" and
// "Files" objects.
func ParseEmbedcfg(data []byte) (Embedcfg, error) {
	var cfg Embedcfg
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Embedcfg{}, fmt.Errorf("embedcfg: %w", err)
	}
	return cfg, nil
}

// Write writes the embedcfg back as JSON.
func (c Embedcfg) Write(path string) error {
	data, err := c.Bytes()
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// Bytes returns the embedcfg as JSON, in the format Write uses.
func (c Embedcfg) Bytes() ([]byte, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// MatchImportPath returns the import path used for dispatch matching:
// TOOLEXEC_IMPORTPATH with its " [p.test]" suffix removed. The external test
// package "p_test" is kept as is, so a rule can match it separately.
func MatchImportPath(importPath string) string {
	if i := strings.LastIndex(importPath, " ["); i >= 0 && strings.HasSuffix(importPath, "]") {
		return importPath[:i]
	}
	return importPath
}
