package daemon_test

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kardianos/service"
	"golang.org/x/sys/windows"

	"github.com/yanang007/gobuildd/internal/daemon"
)

func TestMachineServiceOnly(t *testing.T) {
	var b bytes.Buffer
	if code := daemon.Command([]string{"status", "--user-service"}, "", &b, &b); code != 1 || !strings.Contains(b.String(), "--user-service") {
		t.Fatalf("exit %d: %s", code, b.String())
	}
}

// Replace only the SCM boundary. Exercise the real server start/stop callbacks.
type testSCM struct{ service.System }
type host struct {
	service.Service
	p service.Interface
}

func (testSCM) New(p service.Interface, c *service.Config) (service.Service, error) {
	return host{p: p}, nil
}
func (h host) Logger(chan<- error) (service.Logger, error) { return service.ConsoleLogger, nil }
func (h host) Run() error {
	if err := h.p.Start(h); err != nil {
		return err
	}
	return h.p.Stop(h)
}
func TestSCMCallbacks(t *testing.T) {
	defer service.ChooseSystem(service.AvailableSystems()...)
	service.ChooseSystem(testSCM{service.ChosenSystem()})
	defer log.SetOutput(log.Writer())
	t.Setenv("GOBUILDD_ADDR", "127.0.0.1:0")
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "0")
	t.Setenv("GOBUILDD_EXEC", "0")
	file := filepath.Join(t.TempDir(), "service config.env")
	if err := daemon.Run(file); err == nil {
		t.Fatal("missing registered settings should fail startup")
	}
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := daemon.Run(file); err != nil {
		t.Fatal(err)
	}
}

type registry struct {
	service.System
	cfg *service.Config
}
type registration struct {
	service.Service
	manager *registry
	cfg     *service.Config
}

func (m *registry) New(_ service.Interface, c *service.Config) (service.Service, error) {
	return registration{manager: m, cfg: c}, nil
}
func (r registration) Status() (service.Status, error) {
	return service.StatusUnknown, service.ErrNotInstalled
}
func (r registration) Install() error { r.manager.cfg = r.cfg; return nil }

func TestMachineServiceRegistration(t *testing.T) {
	// The ACL created by installation grants full control to administrators.
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("requires an elevated test token")
	}
	defer service.ChooseSystem(service.AvailableSystems()...)
	m := &registry{System: service.ChosenSystem()}
	service.ChooseSystem(m)
	root := t.TempDir()
	t.Setenv("ProgramData", root)
	t.Setenv("GOBUILDD_ENV_FILE", "")
	var b bytes.Buffer
	path := filepath.Join(root, "settings with spaces.env")
	if code := daemon.Command([]string{"install", "--env-file", path}, "", &b, &b); code != 0 {
		t.Fatal(b.String())
	}
	if m.cfg == nil || m.cfg.UserName != "NT AUTHORITY\\LocalService" || m.cfg.Option[service.OnFailure] != service.OnFailureRestart || m.cfg.Arguments[2] != path {
		t.Fatal("wrong SCM settings")
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sd.String(), ";;;LS)") {
		t.Fatalf("missing LocalService rights: %v", sd.String())
	}
}
