package daemon_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kardianos/service"

	"github.com/yanang007/gobuildd/internal/daemon"
)

func TestUserService(t *testing.T) {
	if service.Platform() != "linux-systemd" {
		t.Skip("requires systemd detection")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("GOBUILDD_ENV_FILE", "")
	t.Setenv("PATH", home)
	// Only systemctl is simulated. The library installs the real unit in a temporary home.
	script := `#!/bin/sh
case "$1" in
is-active) if [ -e "$HOME/running" ]; then echo active; else echo inactive; exit 3; fi ;;
list-unit-files) if [ -e "$HOME/.config/systemd/user/gobuildd-server.service" ]; then echo gobuildd-server.service; fi ;;
--user) shift; if [ "$1" = enable ]; then : > "$HOME/enabled"; fi ;;
enable) if [ -e "$HOME/fail" ]; then exit 1; fi; : > "$HOME/enabled" ;;
start|restart) : > "$HOME/running" ;;
stop) /bin/rm -f "$HOME/running" ;;
esac
`
	if err := os.WriteFile(filepath.Join(home, "systemctl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	run := func(code int, args ...string) {
		t.Helper()
		var b bytes.Buffer
		if got := daemon.Command(append(args, "--user-service"), "", &b, &b); got != code {
			t.Fatalf("%v: exit %d: %s", args, got, b.String())
		}
	}
	run(1, "status")
	config := filepath.Join(home, "server settings.env")
	fail := filepath.Join(home, "fail")
	if err := os.WriteFile(fail, nil, 0600); err != nil {
		t.Fatal(err)
	}
	run(1, "install", "--start", "--env-file", config)
	if err := os.Remove(fail); err != nil {
		t.Fatal(err)
	}
	run(0, "install", "--start", "--env-file", config)
	if _, err := os.Stat(filepath.Join(home, "enabled")); err != nil {
		t.Fatal("retry did not enable unit")
	}
	run(0, "install", "--start", "--env-file", config)
	unit := filepath.Join(home, ".config/systemd/user/gobuildd-server.service")
	data, err := os.ReadFile(unit)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"WantedBy=default.target", "Restart=on-failure", `"--env-file" "` + config + `"`} {
		if !strings.Contains(string(data), s) {
			t.Fatalf("missing %q in %s", s, data)
		}
	}
	run(0, "status")
	run(0, "restart")
	run(0, "stop")
	run(1, "status")
	run(0, "start")
	run(0, "uninstall")
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Fatal("unit not removed")
	}
	if b, err := os.ReadFile(config); err != nil || !strings.Contains(string(b), "GOBUILDD_ADDR=127.0.0.1:8080") {
		t.Fatalf("config %s: %v", b, err)
	}
}
