package server_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/joho/godotenv"

	"github.com/yanang007/gobuildd/internal/server"
)

func TestInitializeEnvFile(t *testing.T) {
	t.Setenv("GOBUILDD_TOKEN", "private-value")
	path := filepath.Join(t.TempDir(), "new", "server.env")
	if err := server.InitEnvFile(path, false, ""); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# GOBUILDD_SKIP_KINDS=index", "# GOBUILDD_PUSH_INTERVAL=15s", "# GOBUILDD_EXEC_DEFAULT_GOROOTS=1"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %q in %s", want, b)
		}
	}
	if strings.Contains(string(b), "private-value") {
		t.Fatal("saved process token")
	}
	v, err := godotenv.Read(path)
	if err != nil || v["GOBUILDD_ADDR"] != ":8080" {
		t.Fatalf("%v %v", v, err)
	}
	if err := server.InitEnvFile(path, true, "/cache"); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(b) {
		t.Fatal("overwrote existing settings")
	}
}

func TestLoadEnvFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "my.env")
	t.Setenv("GOBUILDD_ENV_FILE", path)
	t.Setenv("GOBUILDD_ADDR", "localhost:9999")
	if err := server.LoadEnvFile("", false); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("GOBUILDD_ADDR") != "localhost:9999" {
		t.Fatal("overrode process address")
	}
	const key = "GOBUILDD_ENV_TEST_LITERAL"
	t.Setenv(key, "")
	os.Unsetenv(key)
	if err := os.WriteFile(path, []byte(key+"='C:\\tool\\x$1\\.go$'\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := server.LoadEnvFile("", false); err != nil || os.Getenv(key) != "C:\\tool\\x$1\\.go$" {
		t.Fatalf("got %q, %v", os.Getenv(key), err)
	}
	if err := os.WriteFile(path, []byte("GOBUILDD_TOKEN='sensitive"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := server.LoadEnvFile("", false); err == nil || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("invalid file: %v", err)
	}
}

func TestNoUserConfigDirectory(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("isolate machine settings using ProgramData")
	}
	t.Setenv("APPDATA", "")
	t.Setenv("ProgramData", t.TempDir())
	t.Setenv("GOBUILDD_ENV_FILE", "")
	if err := server.LoadEnvFile("", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(server.SystemDir()); !os.IsNotExist(err) {
		t.Fatal("created a system directory from the foreground")
	}
}

func TestValidateServiceSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.env")
	for _, contents := range []string{"OTEL_TRACES_EXPORTER='invalid\nsecret'", "GOBUILDD_ADDR=invalid", "GOBUILDD_SHARE=1\nGOBUILDD_DIR='" + t.TempDir() + "'", "GOBUILDD_PUSH_INTERVAL='invalid\nsecret'"} {
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if err := server.ValidateEnvFile(path); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("validation error = %v", err)
		}
	}
}
