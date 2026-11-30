package toolexec_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

const winGreet = "C:\\src\\greet.a"
const winHello = "C:\\src\\hello.txt"

func TestImportcfgRoundTrip(t *testing.T) {
	src := "# import config\n" +
		"packagefile fmt=/go/pkg/linux_amd64/fmt.a\n" +
		"packagefile example.com/greet=" + winGreet + "\n" +
		"importmap example.com/old=example.com/new\n" +
		"\n" +
		"packagefile runtime=/go/pkg/linux_amd64/runtime.a\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "importcfg")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := toolexec.ReadImportcfg(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []toolexec.ImportcfgEntry{
		{Kind: "packagefile", Key: "fmt", Value: "/go/pkg/linux_amd64/fmt.a"},
		{Kind: "packagefile", Key: "example.com/greet", Value: winGreet},
		{Kind: "importmap", Key: "example.com/old", Value: "example.com/new"},
		{Kind: "packagefile", Key: "runtime", Value: "/go/pkg/linux_amd64/runtime.a"},
	}
	if !reflect.DeepEqual(cfg.Entries, want) {
		t.Fatalf("entries:\n got %#v\nwant %#v", cfg.Entries, want)
	}

	cfg.Entries[0].Value = "deps/fmt.a"
	cfg.Entries[1].Value = "deps/greet.a"
	cfg.Entries[3].Value = "deps/runtime.a"
	out := filepath.Join(dir, "importcfg.out")
	if err := cfg.Write(out); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	wantText := "# import config\n" +
		"packagefile fmt=deps/fmt.a\n" +
		"packagefile example.com/greet=deps/greet.a\n" +
		"importmap example.com/old=example.com/new\n" +
		"packagefile runtime=deps/runtime.a\n"
	if string(got) != wantText {
		t.Fatalf("written:\n got %q\nwant %q", got, wantText)
	}
}

func TestEmbedcfgRoundTrip(t *testing.T) {
	raw := map[string]any{
		"Patterns": map[string][]string{"hello.txt": {"hello.txt"}},
		"Files":    map[string]string{"hello.txt": winHello, "dir/a.txt": "/src/dir/a.txt"},
	}
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "embedcfg")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := toolexec.ReadEmbedcfg(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Files["hello.txt"] != winHello {
		t.Fatalf("Files[hello.txt] = %q", cfg.Files["hello.txt"])
	}
	if got := cfg.Patterns["hello.txt"]; len(got) != 1 || got[0] != "hello.txt" {
		t.Fatalf("Patterns[hello.txt] = %q", cfg.Patterns["hello.txt"])
	}

	cfg.Files["hello.txt"] = "files/hello.txt"
	cfg.Files["dir/a.txt"] = "files/dir/a.txt"
	out := filepath.Join(dir, "embedcfg.out")
	if err := cfg.Write(out); err != nil {
		t.Fatal(err)
	}
	again, err := toolexec.ReadEmbedcfg(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Files, cfg.Files) || !reflect.DeepEqual(again.Patterns, cfg.Patterns) {
		t.Fatalf("round trip mismatch")
	}
}

func TestMatchImportPath(t *testing.T) {
	cases := []struct{ in, want string }{
		{"example.com/big", "example.com/big"},
		{"example.com/big [example.com/big.test]", "example.com/big"},
		{"example.com/big_test [example.com/big.test]", "example.com/big_test"},
		{"example.com/big.test", "example.com/big.test"},
		{"", ""},
	}
	for _, c := range cases {
		if got := toolexec.MatchImportPath(c.in); got != c.want {
			t.Errorf("MatchImportPath(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
