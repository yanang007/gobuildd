package daemon

import (
	"fmt"
	"strings"

	"github.com/kardianos/service"
)

const cacheRoot = "/var/cache/gobuildd"

// systemd creates the cache directory for User= before starting the daemon.
func prepareSystem(*service.Config, int) error { return nil }

// systemd expands specifiers and environment variables even in quoted arguments.
func configurePaths(cfg *service.Config, personal bool) error {
	escape := strings.NewReplacer("%", "%%", "$", "$$", "\\", "\\\\")
	if strings.ContainsAny(cfg.Executable+cfg.Arguments[2]+cfg.UserName, "\r\n") {
		return fmt.Errorf("service settings must fit on one line")
	}
	cfg.Executable = escape.Replace(cfg.Executable)
	cfg.Arguments[2] = escape.Replace(cfg.Arguments[2])
	return nil
}

func platform(cfg *service.Config, personal bool) error {
	if service.Platform() != "linux-systemd" {
		return fmt.Errorf("service management requires systemd")
	}
	target := "multi-user.target"
	if personal {
		target = "default.target"
	}
	cfg.Option["SystemdScript"] = unit + target + "\n"
	return nil
}

const unit = `[Unit]
Description={{Description}}
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
{{if UserName}}User={{UserName}}
CacheDirectory=gobuildd
CacheDirectoryMode=0700
{{end}}ExecStart={{Path | cmd}}{{range Arguments}} {{. | cmd}}{{end}}
Restart=on-failure
RestartSec=5
TimeoutStopSec=45

[Install]
WantedBy=`
