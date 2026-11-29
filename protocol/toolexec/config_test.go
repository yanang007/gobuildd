package toolexec_test

import (
	"reflect"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

func TestRewriteImportConfig(t *testing.T) {
	cfg, err := toolexec.ParseImportConfig([]byte("# import config\r\nimportmap old=vendor/new\r\npackagefile vendor/new=C:\\cache dir\\pkg=a\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.PackageFile["vendor/new"]; got != "C:\\cache dir\\pkg=a" {
		t.Fatalf("archive = %q", got)
	}
	cfg.PackageFile["vendor/new"] = "in/a"
	data, err := cfg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	again, err := toolexec.ParseImportConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	if again.ImportMap["old"] != "vendor/new" || again.PackageFile["vendor/new"] != "in/a" {
		t.Fatalf("rewritten config %s", data)
	}
	for _, bad := range []string{"packagestuff a=b", "packagefile a", "importmap =b", "packagefile a="} {
		if _, err := toolexec.ParseImportConfig([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	cfg.PackageFile["vendor/new"] = "in/a\npackagefile extra=in/b"
	if _, err := cfg.Marshal(); err == nil {
		t.Error("serialized a multiline archive path")
	}
}

func TestRewriteEmbedConfig(t *testing.T) {
	data := []byte("{\"Patterns\":{\"dir/*\":[\"dir/a.txt\"]},\"Files\":{\"dir/a.txt\":\"C:\\\\pkg\\\\a.txt\"}}")
	cfg, err := toolexec.ParseEmbedConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Files["dir/a.txt"]; got != "C:\\pkg\\a.txt" {
		t.Fatalf("embedded path = %q", got)
	}
	cfg.Files["dir/a.txt"] = "in/0"
	data, err = cfg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	again, err := toolexec.ParseEmbedConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Patterns, map[string][]string{"dir/*": {"dir/a.txt"}}) || again.Files["dir/a.txt"] != "in/0" {
		t.Fatalf("rewritten embedcfg %s", data)
	}
	for _, bad := range []string{"{}", "{\"Files\":{}}", "{\"Patterns\":{},\"Files\":{}} {}", "{\"Patterns\":{},\"Files\":{}}\u00a0", "{\"Patterns\":{},\"Files\":{},\"future\":{}}"} {
		if _, err := toolexec.ParseEmbedConfig([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
