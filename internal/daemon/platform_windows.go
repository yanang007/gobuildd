package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/kardianos/service"
	"golang.org/x/sys/windows"

	"github.com/yanang007/gobuildd/internal/server"
)

func platform(cfg *service.Config, personal bool) error {
	if personal {
		return errors.New("Windows supports machine services only; omit --user-service")
	}
	if cfg.UserName == "" {
		cfg.UserName = `NT AUTHORITY\LocalService`
	}
	cfg.Option[service.OnFailure] = service.OnFailureRestart
	cfg.Option[service.OnFailureDelayDuration] = "5s"
	return nil
}

func prepare(cfg *service.Config, path string, personal bool) error {
	var sid *windows.SID
	var err error
	if strings.EqualFold(cfg.UserName, `NT AUTHORITY\LocalService`) {
		sid, err = windows.CreateWellKnownSid(windows.WinLocalServiceSid)
	} else {
		sid, _, _, err = windows.LookupSID("", cfg.UserName)
		cfg.Option["Password"] = os.Getenv("GOBUILDD_SERVICE_PASSWORD")
	}
	if err != nil {
		return err
	}
	base := server.SystemDir()
	cache := filepath.Join(base, "cache")
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	for _, dir := range []string{cache, filepath.Join(base, "gobuildd-exec")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err := protect(dir, sid, true); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(path); err == nil {
		// Leave operator-managed files and their ACLs intact.
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := server.InitEnvFile(path, true, cache); err != nil {
		return err
	}
	return protect(path, sid, false)
}

// Keep administrative control of the file. Grant the service only read
// access to settings and inheritable modify access to its two data trees.
func protect(path string, sid *windows.SID, data bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() != data {
		return fmt.Errorf("unexpected service path %s", path)
	}
	flags, access := "", "FR"
	if data {
		flags, access = "OICI", "0x1301bf"
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;" + flags + ";FA;;;SY)(A;" + flags + ";FA;;;BA)(A;" + flags + ";" + access + ";;;" + sid.String() + ")")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// Run connects to SCM before doing any server initialization.
func Run(path string) error {
	p := &program{path: path, done: make(chan error, 1)}
	s, err := service.New(p, &service.Config{Name: name})
	if err != nil {
		return err
	}
	// Return an unexpected serving error to main even while SCM is
	// waiting for a stop command. Normal stops wait for SCM acknowledgement.
	stopped := make(chan error, 1)
	p.failed = make(chan error, 1)
	go func() { stopped <- s.Run() }()
	select {
	case err := <-stopped:
		return err
	case err := <-p.failed:
		return err
	}
}

type program struct {
	path   string
	cancel context.CancelFunc
	done   chan error
	failed chan error
}

type eventWriter struct{ logger service.Logger }

func (w eventWriter) Write(b []byte) (int, error) {
	if err := w.logger.Info(strings.TrimSpace(string(b))); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (p *program) Start(s service.Service) error {
	logger, err := s.Logger(nil)
	if err != nil {
		return err
	}
	log.SetOutput(eventWriter{logger})
	if err := server.LoadEnvFile(p.path, true); err != nil {
		logger.Error(err.Error())
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	ready := make(chan struct{})
	go func() {
		err := server.Run(ctx, func(net.Addr) { close(ready) })
		if err != nil {
			logger.Error(err.Error())
			// An unexpected exit after startup must be visible to SCM recovery.
			if ctx.Err() == nil {
				select {
				case <-ready:
					p.failed <- err
				default:
				}
			}
		}
		p.done <- err
	}()
	select {
	case <-ready:
		return nil
	case err := <-p.done:
		cancel()
		return err
	}
}

func (p *program) Stop(service.Service) error {
	p.cancel()
	return <-p.done
}
