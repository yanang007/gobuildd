package daemon_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kardianos/service"

	"github.com/yanang007/gobuildd/internal/daemon"
)

func TestLaunchDaemonRequiresExistingAccount(t *testing.T) {
	var b bytes.Buffer
	t.Setenv("PATH", t.TempDir())
	if code := daemon.Command([]string{"install"}, "", &b, &b); code != 1 || !strings.Contains(b.String(), "--user") {
		t.Fatalf("exit %d: %s", code, b.String())
	}
}

type launchManager struct {
	service.System
	cfg     *service.Config
	running bool
}
type agent struct {
	service.Service
	manager *launchManager
}

func (m *launchManager) New(_ service.Interface, cfg *service.Config) (service.Service, error) {
	m.cfg = cfg
	return agent{manager: m}, nil
}
func (s agent) Status() (service.Status, error) {
	if s.manager.running {
		return service.StatusRunning, nil
	}
	return service.StatusUnknown, service.ErrNotInstalled
}
func (s agent) Install() error { return nil }
func (s agent) Start() error   { s.manager.running = true; return nil }

func TestRegisterLaunchAgent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires a login user")
	}
	defer service.ChooseSystem(service.AvailableSystems()...)
	manager := &launchManager{System: service.ChosenSystem()}
	service.ChooseSystem(manager)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GOBUILDD_ENV_FILE", "")
	var b bytes.Buffer
	if code := daemon.Command([]string{"install", "--user-service", "--start"}, "", &b, &b); code != 0 {
		t.Fatal(b.String())
	}
	cfg := manager.cfg
	path := filepath.Join(home, "Library", "Application Support", "gobuildd", "server.env")
	if !manager.running || cfg.Option["UserService"] != true || !reflect.DeepEqual(cfg.Arguments, []string{"--service-mode", "--env-file", path}) || cfg.Option["LogDirectory"] != filepath.Join(home, "Library", "Logs") {
		t.Fatalf("unexpected registration: %+v", cfg)
	}
	if code := daemon.Command([]string{"status"}, "", &b, &b); code == 0 {
		t.Fatal("system status reported the login agent")
	}
}
