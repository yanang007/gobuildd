// Package dispatchstats collects the decisions made by sibling toolexec
// processes for the stats line of one GOCACHEPROG session.
package dispatchstats

import (
	"bufio"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Go starts prog and its tool wrappers as direct children. Concurrent Go
// commands therefore use different spools, even when sharing a cache dir.
func spoolPath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "gobuildd-dispatch", strconv.Itoa(os.Getppid()))
}

type Spool struct{ file *os.File }

// Start is called before prog's handshake. A fresh Go command discards any
// previous contents left by an interrupted prog with a recycled parent PID.
func Start() *Spool {
	path := spoolPath()
	if path == "" || os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return nil
	}
	return &Spool{f}
}

func (s *Spool) Close() {
	if s != nil {
		s.file.Close()
		os.Remove(s.file.Name())
	}
}

// Append uses one append-mode write per decision. Only prog creates a spool.
func Append(decision string) {
	f, err := os.OpenFile(spoolPath(), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return
	}
	defer f.Close()
	f.WriteString(decision + "\n")
}

// Summary is read once, after Go has waited for its wrappers and closed the
// cache. With multiple reasons, repeated ones carry their individual counts.
func (s *Spool) Summary() string {
	var remote, fallbacks int
	reasons := map[string]int{}
	if s != nil {
		sc := bufio.NewScanner(s.file)
		for sc.Scan() {
			switch line := sc.Text(); {
			case line == "remote":
				remote++
			case strings.HasPrefix(line, "fallback:"):
				fallbacks++
				reasons[strings.TrimPrefix(line, "fallback:")]++
			}
		}
	}
	result := fmt.Sprintf("dispatch=%d fallback=%d", remote, fallbacks)
	if fallbacks == 0 {
		return result
	}
	parts := slices.Sorted(maps.Keys(reasons))
	for i, key := range parts {
		if n := reasons[key]; len(parts) > 1 && n > 1 {
			parts[i] += "*" + strconv.Itoa(n)
		}
	}
	return result + "(" + strings.Join(parts, ",") + ")"
}
