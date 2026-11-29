package native

import (
	"context"
	"fmt"
	"go/build"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// DefaultGOROOTPatterns locates preinstalled native compilers without requiring
// a go command on PATH. Configured patterns take priority over these defaults.
func DefaultGOROOTPatterns() []string {
	home, _ := os.UserHomeDir()
	mise := os.Getenv("MISE_DATA_DIR")
	if mise == "" {
		data := os.Getenv("XDG_DATA_HOME")
		if data == "" && runtime.GOOS == "windows" {
			data = os.Getenv("LOCALAPPDATA")
		}
		if data == "" && home != "" {
			data = filepath.Join(home, ".local", "share")
		}
		if data != "" {
			mise = filepath.Join(data, "mise")
		}
	}
	mod := os.Getenv("GOMODCACHE")
	if mod == "" {
		if paths := filepath.SplitList(build.Default.GOPATH); len(paths) > 0 && paths[0] != "" {
			mod = filepath.Join(paths[0], "pkg", "mod")
		}
	}
	var local string
	if runtime.GOOS != "windows" {
		local = "/usr/local/go"
	}
	patterns := defaultPatterns(home, mise, mod, local)
	if root := runtime.GOROOT(); filepath.IsAbs(root) {
		patterns = append(patterns, root)
	}
	return patterns
}

func defaultPatterns(home, mise, mod, local string) []string {
	var patterns []string
	if mise != "" {
		root := filepath.Join(mise, "installs", "go", "*")
		patterns = append(patterns, root, filepath.Join(root, "go"))
	}
	if home != "" {
		patterns = append(patterns, filepath.Join(home, "sdk", "go*"))
	}
	if mod != "" {
		patterns = append(patterns, filepath.Join(mod, "golang.org", "toolchain@v*-go*."+runtime.GOOS+"-"+runtime.GOARCH))
	}
	if local != "" {
		patterns = append(patterns, local)
	}
	return patterns
}

func discover(patterns []string) (map[string]string, error) {
	name := "compile"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	registry := make(map[string]string)
	seen := make(map[string]bool)
	for _, pattern := range patterns {
		if !filepath.IsAbs(pattern) {
			return nil, fmt.Errorf("executor GOROOT pattern must be absolute: %q", pattern)
		}
		// A literal installation path can itself contain glob metacharacters.
		roots := []string{pattern}
		if _, err := os.Stat(pattern); err != nil {
			roots, err = filepath.Glob(pattern)
			if err != nil {
				return nil, fmt.Errorf("executor GOROOT pattern %q: %w", pattern, err)
			}
		}
		// Glob returns roots in lexical order. The first matching version wins.
		for _, root := range roots {
			binary := filepath.Join(root, "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH, name)
			if seen[binary] {
				continue
			}
			seen[binary] = true
			if _, err := os.Stat(binary); os.IsNotExist(err) {
				continue
			}
			version, err := probe(context.Background(), binary, []string{})
			if err != nil || !strings.HasPrefix(version, "compile version ") {
				log.Printf("executor: ignoring %q: invalid compiler probe (version=%q, err=%v)", binary, version, err)
				continue
			}
			if _, ok := registry[version]; !ok {
				registry[version] = binary
			}
		}
	}
	return registry, nil
}

func probe(ctx context.Context, binary string, env []string) (string, error) {
	cmd := exec.CommandContext(ctx, binary, "-V=full")
	cmd.Env = env
	v, err := cmd.Output()
	return strings.TrimSpace(string(v)), err
}
