package daemon

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/kardianos/service"
)

const cacheRoot = "/Library/Caches/gobuildd"

func platform(cfg *service.Config, personal bool) error {
	// The library queries launchctl in the caller's domain. Never let
	// a same-named LaunchAgent answer a system status request or vice versa.
	if personal && os.Geteuid() == 0 {
		return errors.New("manage a LaunchAgent as the logged-in user")
	}
	if !personal && os.Geteuid() != 0 {
		return errors.New("use sudo for a LaunchDaemon or --user-service for a LaunchAgent")
	}
	cfg.Option["LaunchdConfig"] = plist
	return nil
}

func configurePaths(cfg *service.Config, personal bool) error {
	if !personal {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "Library", "Logs")
	cfg.Option["LogDirectory"] = dir
	return os.MkdirAll(dir, 0700)
}

func prepareSystem(cfg *service.Config, uid int) error {
	// launchd opens both streams as UserName before it execs the daemon.
	// The account cannot create files under /var/log. Preserve existing logs.
	cfg.Option["LogDirectory"] = "/var/log"
	for _, suffix := range []string{".out.log", ".err.log"} {
		path := filepath.Join("/var/log", cfg.Name+suffix)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if err := errors.Join(f.Chown(uid, -1), f.Close()); err != nil {
			return err
		}
	}
	if err := os.Mkdir(cacheRoot, 0700); err != nil {
		if os.IsExist(err) {
			return nil
		}
		return err
	}
	return os.Chown(cacheRoot, uid, -1)
}

// Give outstanding HTTP requests and final metrics and trace exports time to finish.
const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>{{Name | html}}</string>
<key>ProgramArguments</key><array>
<string>{{Path | html}}</string>
{{range Arguments}}<string>{{. | html}}</string>
{{end}}</array>
{{if UserName}}<key>UserName</key><string>{{UserName | html}}</string>
{{end}}<key>StandardOutPath</key><string>{{StandardOutPath | html}}</string>
<key>StandardErrorPath</key><string>{{StandardErrorPath | html}}</string>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ThrottleInterval</key><integer>5</integer>
<key>ExitTimeOut</key><integer>45</integer>
</dict></plist>`
