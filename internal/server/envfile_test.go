package server_test

import (
	"github.com/joho/godotenv"
	"github.com/yanang007/gobuildd/internal/server"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
