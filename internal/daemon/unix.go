//go:build linux

package daemon

import (
	"fmt"
	"github.com/kardianos/service"
	"github.com/yanang007/gobuildd/internal/server"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
)

// Run executes the registered command under the Unix manager's signal policy.
func Run(path string) error {
	if err := server.LoadEnvFile(path, true); err != nil {
		return err
	}
	return server.Main()
}

func prepare(cfg *service.Config, path string, personal bool) error {
	if err := escapeUnit(cfg); err != nil {
		return err
	}
	if personal {
		return server.InitEnvFile(path, true, "")
	}
	if cfg.UserName == "" {
		return fmt.Errorf("system installation requires --user NAME")
	}
	u, err := user.Lookup(cfg.UserName)
	if err != nil {
		return err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return err
	}
	if err := prepareCache(uid); err != nil {
		return err
	}
	// The account can traverse the system directory. Only the owner can read the file.
	if _, err := os.Lstat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0711); err != nil {
		return err
	}
	return server.InitServiceFile(path, filepath.Join(cacheRoot, "cache"), uid)
}
