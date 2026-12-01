package envconf_test

import (
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/envconf"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

func TestOTLPTraceSetting(t *testing.T) {
	for _, tc := range []struct{ setting, generic, traces, want string }{
		{"ENDPOINT", "", "", ""},
		{"ENDPOINT", "https://collector/base/", "", "https://collector/base/v1/traces"},
		{"ENDPOINT", "https://collector/base?tenant=ci", "", "https://collector/base/v1/traces?tenant=ci"},
		{"ENDPOINT", "https://collector/base", "https://other/path", "https://other/path"},
		{"PROTOCOL", "grpc", "", "grpc"},
		{"PROTOCOL", "grpc", "http/protobuf", "http/protobuf"},
	} {
		values := map[string]string{
			"OTEL_EXPORTER_OTLP_" + tc.setting:        tc.generic,
			"OTEL_EXPORTER_OTLP_TRACES_" + tc.setting: tc.traces,
		}
		got := envconf.OTLPTraceSetting(func(k string) string { return values[k] }, tc.setting)
		if got != tc.want {
			t.Errorf("%s generic %q, traces %q: got %q, want %q", tc.setting, tc.generic, tc.traces, got, tc.want)
		}
	}
}

// skipKinds parses GOBUILDD_SKIP_KINDS=value as a KindSet.
func skipKinds(t *testing.T, value string) (gocache.Set, error) {
	t.Helper()
	t.Setenv("GOBUILDD_SKIP_KINDS", value)
	var cfg struct{ envconf.SkipKindsEnv }
	err := envconf.Parse(&cfg)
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
