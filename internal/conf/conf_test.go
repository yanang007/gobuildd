package conf_test

import (
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/internal/conf"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// skipKinds parses GOBUILDD_SKIP_KINDS=value as a KindSet.
func skipKinds(t *testing.T, value string) (gocache.Set, error) {
	t.Helper()
	t.Setenv("GOBUILDD_SKIP_KINDS", value)
	var cfg struct{ conf.SkipKindsEnv }
	err := envx.Parse(&cfg)
	return gocache.Set(cfg.SkipKinds), err
}

func TestSkipKindsDefaultsToIndex(t *testing.T) {
	got, err := skipKinds(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "index" {
		t.Errorf("unset SKIP_KINDS = %s, want index", got)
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
		got, err := skipKinds(t, tc.in)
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
		_, err := skipKinds(t, in)
		if err == nil {
			t.Errorf("SKIP_KINDS=%q succeeded, want an error", in)
			continue
		}
		if !strings.Contains(err.Error(), "GOBUILDD_SKIP_KINDS") {
			t.Errorf("SKIP_KINDS=%q: error does not name the variable: %v", in, err)
		}
		if in == "indexes" && !strings.Contains(err.Error(), `unknown kind "indexes", want none, all or a list of index, archive, testlog, empty, other`) {
			t.Errorf("error does not name the bad kind and the choices: %v", err)
		}
	}
}
