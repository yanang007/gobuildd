// Package daemon installs and controls the server through the host service manager.
package daemon

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/kardianos/service"
	"github.com/yanang007/gobuildd/internal/server"
)

const name = "gobuildd-server"
const usage = `usage: gobuildd-server service <command> [--user-service]

  install [--user NAME] [--env-file PATH] [--start]
  start | stop | restart | status | uninstall

Use --user-service for a user service on Linux or macOS.
System installation on Unix requires an existing --user NAME.`

// Command runs a service subcommand and returns its CLI exit code.
func Command(args []string, path string, out, errs io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errs, usage)
		return 2
	}
	action := args[0]
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	fs.SetOutput(errs)
	fs.Usage = func() { fmt.Fprintln(errs, usage) }
	var account string
	var start, personal bool
	fs.BoolVar(&personal, "user-service", false, "manage the current user's service")
	switch action {
	case "help", "--help", "-h":
		fmt.Fprintln(out, usage)
		return 0
	case "install":
		fs.StringVar(&account, "user", "", "existing service account")
		fs.StringVar(&path, "env-file", path, "dotenv file")
		fs.BoolVar(&start, "start", false, "start after installation")
	case "start", "stop", "restart", "status", "uninstall":
	default:
		fs.Usage()
		return 2
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || personal && account != "" {
		fs.Usage()
		return 2
	}
	if err := control(action, options{path: path, account: account, personal: personal, start: start}, out); err != nil {
		fmt.Fprintf(errs, "%s: %v\n", name, err)
		return 1
	}
	return 0
}

type options struct {
	path, account   string
	personal, start bool
}

func control(action string, o options, out io.Writer) error {
	account, personal := o.account, o.personal
	cfg := &service.Config{Name: name, DisplayName: name, Description: "GoBuild.d cache server", UserName: account, Option: service.KeyValue{"UserService": personal}}
	if action == "install" && runtime.GOOS != "windows" && !personal && account == "" {
		return errors.New("system installation requires --user NAME")
	}
	if err := platform(cfg, personal); err != nil {
		return err
	}
	svc, err := service.New(nil, cfg)
	if err != nil {
		return err
	}
	switch action {
	case "start":
		return svc.Start()
	case "stop":
		return svc.Stop()
	case "restart":
		return svc.Restart()
	case "uninstall":
		// A failed unit must also be removable.
		if state, _ := svc.Status(); state == service.StatusRunning {
			if err := svc.Stop(); err != nil {
				return err
			}
		}
		return svc.Uninstall()
	}
	state, err := svc.Status()
	if action == "status" {
		if err != nil {
			return err
		}
		switch state {
		case service.StatusRunning:
			fmt.Fprintln(out, name+": Service is running")
			return nil
		case service.StatusStopped:
			return errors.New("service has stopped")
		default:
			return errors.New("service status unknown")
		}
	}
	if err != nil && !errors.Is(err, service.ErrNotInstalled) {
		return err
	}
	if err == nil {
		// A previous systemd installation may have written the unit but failed
		// before it could enable it. Retry that step without replacing the unit.
		if svc.Platform() == "linux-systemd" {
			args := []string{"enable", name + ".service"}
			if personal {
				args = append([]string{"--user"}, args...)
			}
			if data, err := exec.Command("systemctl", args...).CombinedOutput(); err != nil {
				return fmt.Errorf("systemctl enable: %w: %s", err, data)
			}
		}
		fmt.Fprintln(out, "Service already installed. To change the registration, uninstall it first.")
		if o.start && state != service.StatusRunning {
			return svc.Start()
		}
		return nil
	}
	path, err := server.EnvPath(o.path, !personal, false)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cfg.Executable = exe
	cfg.Arguments = []string{"--service-mode", "--env-file", path}
	if err := prepare(cfg, path, personal); err != nil {
		return err
	}
	if err := server.ValidateEnvFile(path); err != nil {
		return err
	}
	if !personal {
		warnLocation(exe)
	}
	// Recreate with the completed configuration, including install-only options.
	svc, err = service.New(nil, cfg)
	if err != nil {
		return err
	}
	if err := svc.Install(); err != nil {
		return err
	}
	fmt.Fprintf(out, "Installed %s using %s and %s\n", name, exe, path)
	if o.start {
		return svc.Start()
	}
	return nil
}

func warnLocation(exe string) {
	home, _ := os.UserHomeDir()
	for _, base := range []string{home, os.TempDir(), os.Getenv("LOCALAPPDATA")} {
		if base == "" {
			continue
		}
		if rel, err := filepath.Rel(base, exe); err == nil && filepath.IsLocal(rel) {
			log.Printf("WARNING: use an administrator-controlled directory for %s", exe)
			return
		}
	}
	if info, err := os.Stat(filepath.Dir(exe)); err == nil && info.Mode().Perm()&0002 != 0 && runtime.GOOS != "windows" {
		log.Printf("WARNING: check directory permissions for %s", exe)
	}
}
