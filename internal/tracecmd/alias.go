package tracecmd

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// toolexecAliasName is the base name of the toolexec alias. cmd/go passes
// long command lines in a response file only to a program named compile,
// link, cgo, asm or cover (useResponseFile in
// src/cmd/go/internal/work/exec.go, Go 1.25.12), and under -toolexec that
// program is the wrapper, so trace exec names its wrapper compile.
const toolexecAliasName = "compile"

// IsToolexecAlias reports whether argv[0] names the compile wrapper.
// Use the invocation name because resolving a symlink loses the alias.
func IsToolexecAlias(argv0 string) bool {
	name := filepath.Base(argv0)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(name, toolexecAliasName) || strings.EqualFold(name, toolexecAliasName+".exe")
	}
	return name == toolexecAliasName
}

// aliasMaker creates the toolexec alias of the gobuildd binary. Its fields
// are the file system operations it uses, so tests can make them fail.
type aliasMaker struct {
	goos     string
	cacheDir func() (string, error)
	stat     func(name string) (os.FileInfo, error)
	mkdirAll func(path string, perm os.FileMode) error
	// link creates newname as an alias of oldname: a symlink on Unix, a
	// hardlink on Windows.
	link func(oldname, newname string) error
	// copy, when not nil, is the fallback for a failed link.
	copy   func(src, dst string) error
	rename func(oldpath, newpath string) error
}

// newAliasMaker returns the aliasMaker of the running OS, with the user
// cache dir of environ, the environment trace exec runs its command in.
func newAliasMaker(environ []string) aliasMaker {
	m := aliasMaker{
		goos:     runtime.GOOS,
		cacheDir: func() (string, error) { return userCacheDir(environ, runtime.GOOS) },
		stat:     os.Stat,
		mkdirAll: os.MkdirAll,
		link:     os.Symlink,
		rename:   os.Rename,
	}
	if m.goos == "windows" {
		// Symlinks need a privilege on Windows; a hardlink does not, but
		// fails across volumes, so a copy is the fallback.
		m.link, m.copy = os.Link, copyFile
	}
	return m
}

// userCacheDir is os.UserCacheDir computed from environ instead of the
// process environment, for goos.
func userCacheDir(environ []string, goos string) (string, error) {
	get := func(key string) string {
		v := ""
		for _, kv := range environ {
			k, val, _ := strings.Cut(kv, "=")
			if k == key || goos == "windows" && strings.EqualFold(k, key) {
				v = val
			}
		}
		return v
	}
	var dir string
	switch goos {
	case "windows":
		if dir = get("LocalAppData"); dir == "" {
			return "", errors.New("%LocalAppData% is not defined")
		}
	case "darwin", "ios":
		if dir = get("HOME"); dir == "" {
			return "", errors.New("$HOME is not defined")
		}
		dir += "/Library/Caches"
	case "plan9":
		if dir = get("home"); dir == "" {
			return "", errors.New("$home is not defined")
		}
		dir += "/lib/cache"
	default:
		if dir = get("XDG_CACHE_HOME"); dir == "" {
			if dir = get("HOME"); dir == "" {
				return "", errors.New("neither $XDG_CACHE_HOME nor $HOME are defined")
			}
			dir += "/.cache"
		} else if !strings.HasPrefix(dir, "/") {
			// os.UserCacheDir's rule on Unix, whatever the host OS.
			return "", errors.New("path in $XDG_CACHE_HOME is relative")
		}
	}
	return dir, nil
}

// aliasKey names the alias directory of the gobuildd binary at the
// absolute path self with the given size and modification time, so an
// upgraded binary gets a new directory.
func aliasKey(self string, size int64, mtime time.Time) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%d\x00%d", self, size, mtime.UnixNano())
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// make returns the absolute path of the alias of the gobuildd binary at
// self, <user cache dir>/gobuildd/toolexec/<key>/compile[.exe], creating
// it if needed. It creates the alias under a temporary name in the same
// directory and renames it into place. An existing alias is reused, also
// when the rename fails because another process created it or runs it.
// Old key directories are left alone.
func (m aliasMaker) make(self string) (string, error) {
	self, err := filepath.Abs(self)
	if err != nil {
		return "", err
	}
	fi, err := m.stat(self)
	if err != nil {
		return "", err
	}
	base, err := m.cacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "gobuildd", "toolexec", aliasKey(self, fi.Size(), fi.ModTime()))
	name := toolexecAliasName
	if m.goos == "windows" {
		name += ".exe"
	}
	alias := filepath.Join(dir, name)
	if m.usable(alias) {
		return alias, nil
	}
	if err := m.mkdirAll(dir, 0o777); err != nil {
		return "", err
	}
	tmp, err := tempName(dir, name)
	if err != nil {
		return "", err
	}
	if err := m.link(self, tmp); err != nil {
		if m.copy == nil {
			return "", err
		}
		if cerr := m.copy(self, tmp); cerr != nil {
			os.Remove(tmp)
			return "", fmt.Errorf("%w; copy: %w", err, cerr)
		}
	}
	if err := m.rename(tmp, alias); err != nil {
		os.Remove(tmp)
		if m.usable(alias) {
			return alias, nil
		}
		return "", err
	}
	return alias, nil
}

// usable reports whether the alias at path exists and resolves to a
// regular file. It is never partly written: it only appears by rename.
func (m aliasMaker) usable(path string) bool {
	fi, err := m.stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// tempName returns an unused temporary name for name in dir.
func tempName(dir, name string) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return filepath.Join(dir, "."+name+"."+hex.EncodeToString(b[:])+".tmp"), nil
}

// copyFile copies the executable src to the new file dst.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o777)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
