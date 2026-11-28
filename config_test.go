package main

import (
	"strings"
	"testing"

	"github.com/yanang007/gocached/protocol/gocache"
)

// skipKindsFromEnv reads GOCACHED_SKIP_KINDS=value through both configs and
// checks they agree.
func skipKindsFromEnv(t *testing.T, value string) (gocache.Set, error) {
	t.Helper()
	t.Setenv("GOCACHED_DIR", t.TempDir())
	t.Setenv("GOCACHED_SHARE", "")
	t.Setenv("GOCACHED_SKIP_KINDS", value)
	p, perr := progConfigFromEnv()
	s, serr := serveConfigFromEnv()
	if (perr == nil) != (serr == nil) {
		t.Fatalf("SKIP_KINDS=%q: prog error %v, serve error %v", value, perr, serr)
	}
	if perr == nil && p.SkipKinds != s.SkipKinds {
		t.Fatalf("SKIP_KINDS=%q: prog %s, serve %s", value, gocache.Set(p.SkipKinds), gocache.Set(s.SkipKinds))
	}
	return gocache.Set(p.SkipKinds), perr
}

func TestSkipKindsDefaultsToIndex(t *testing.T) {
	got, err := skipKindsFromEnv(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "index" {
		t.Errorf("default skip kinds = %s, want index", got)
	}
}

func TestSkipKindsParsesNames(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"index", "index"},
		{"index, testlog", "index,testlog"},
		{"testlog,index", "index,testlog"},
		{"none", "none"},
		{"all", "index,archive,testlog,empty,other"},
		{" all ", "index,archive,testlog,empty,other"},
	} {
		got, err := skipKindsFromEnv(t, tc.in)
		if err != nil {
			t.Errorf("SKIP_KINDS=%q: %v", tc.in, err)
			continue
		}
		if got.String() != tc.want {
			t.Errorf("SKIP_KINDS=%q = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestSkipKindsRejectsUnknownNames(t *testing.T) {
	for _, in := range []string{"indexes", "index,", "none,index", "all,index", "INDEX", " "} {
		_, err := skipKindsFromEnv(t, in)
		if err == nil {
			t.Errorf("SKIP_KINDS=%q succeeded, want an error", in)
			continue
		}
		if !strings.Contains(err.Error(), "GOCACHED_SKIP_KINDS") {
			t.Errorf("SKIP_KINDS=%q: error does not name the variable: %v", in, err)
		}
		if in == "indexes" && !strings.Contains(err.Error(), `unknown kind "indexes", want none, all or a list of index, archive, testlog, empty, other`) {
			t.Errorf("error does not name the bad kind and the choices: %v", err)
		}
	}
}
