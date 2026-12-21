//go:build linux || darwin

package daemon

import (
	"os"
	"os/user"
	"path/filepath"

	"strconv"

	"github.com/kardianos/service"

	"github.com/yanang007/gobuildd/internal/server"
)

// Run executes the registered command under the Unix manager's signal policy.
func Run(path string) error {
	if err := server.LoadEnvFile(path, true); err != nil {
		return err
	}
	return server.Main()
}

func prepare(cfg *service.Config, path string, personal bool) error {
	if err := configurePaths(cfg, personal); err != nil {
		return err
	}

	if personal {
		return server.InitEnvFile(path, true, "")
	}

	u, err := user.Lookup(cfg.UserName)
	if err != nil {
		return err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return err
	}
	if err := prepareSystem(cfg, uid); err != nil {
		return err
	}
	// The account can traverse the system directory. Only the owner can read the file.
	if _, err := os.Lstat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := makeParents(filepath.Dir(path)); err != nil {
		return err
	}
	return server.InitServiceFile(path, filepath.Join(cacheRoot, "cache"), uid)
}

// Restore traverse permission even under a restrictive installer umask.
// Never change an existing directory's permissions.
func makeParents(dir string) error {
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		return err
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := makeParents(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0711); err != nil {
		return err
	}
	return os.Chmod(dir, 0711)
}
