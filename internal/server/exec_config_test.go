package server

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/conf"
)

// parseExec parses env into a Config as ConfigFromEnv does, without the
// process environment.
func parseExec(t *testing.T, env map[string]string) (Config, error) {
	t.Helper()
	var c Config
	values := map[string]string{}
	for k, v := range env {
		values[k] = v
	}
	return c, conf.ParseMap(&c, values)
}

func TestResolveExecDefaultsCapacityToTheCPUs(t *testing.T) {
	for _, v := range []string{"", "  "} {
		c, err := parseExec(t, map[string]string{"GOBUILDD_EXEC_RESOURCES": v})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.resolveExec(8, ""); err != nil {
			t.Fatal(err)
		}
		if len(c.exec.capacity) != 1 || c.exec.capacity["cpu"] != 8 {
			t.Errorf("%q: capacity %v, want cpu=8", v, c.exec.capacity)
		}
		if got := c.exec.demand.For("any/pkg"); len(got) != 1 || got["cpu"] != 1 {
			t.Errorf("%q: default demand %v, want cpu=1", v, got)
		}
	}
}

func TestExecSettingsAreTyped(t *testing.T) {
	c, err := parseExec(t, map[string]string{
		"GOBUILDD_EXEC_RESOURCES":      "cpu=4,mem=16",
		"GOBUILDD_EXEC_DEFAULT_DEMAND": "cpu=2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.ExecResources["mem"] != 16 || c.ExecDefaultDemand["cpu"] != 2 {
		t.Errorf("resources %v, default demand %v", c.ExecResources, c.ExecDefaultDemand)
	}
	if err := c.resolveExec(1, ""); err != nil {
		t.Fatal(err)
	}
	if got := c.exec.demand.For("any/pkg"); got["cpu"] != 2 {
		t.Errorf("default demand %v, want cpu=2", got)
	}
}

func TestExecParseErrorsNameTheVariable(t *testing.T) {
	for _, tc := range []struct {
		name, value, want string
	}{
		{"GOBUILDD_EXEC_RESOURCES", "cpu=x", `GOBUILDD_EXEC_RESOURCES "cpu=x"`},
		{"GOBUILDD_EXEC_RESOURCES", ",", `GOBUILDD_EXEC_RESOURCES ",": no dimensions`},
		{"GOBUILDD_EXEC_DEFAULT_DEMAND", "cpu=x", `GOBUILDD_EXEC_DEFAULT_DEMAND "cpu=x"`},
	} {
		if _, err := parseExec(t, map[string]string{tc.name: tc.value}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s=%s: err = %v, want it to contain %s", tc.name, tc.value, err, tc.want)
		}
	}
}

func TestResolveExecCheckErrorsNameTheVariable(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want []string
	}{
		{map[string]string{"GOBUILDD_EXEC_RESOURCES": "cpu=4", "GOBUILDD_EXEC_DEFAULT_DEMAND": "mem=1"},
			[]string{`GOBUILDD_EXEC_DEFAULT_DEMAND "mem=1"`, `"mem"`}},
		{map[string]string{"GOBUILDD_EXEC_RESOURCES": "cpu=4", "GOBUILDD_EXEC_DEMAND": `^a$=>cpu=1;^b$=>gpu=1`},
			[]string{"GOBUILDD_EXEC_DEMAND", "demand rule ^b$"}},
	} {
		c, err := parseExec(t, tc.env)
		if err != nil {
			t.Fatal(err)
		}
		err = c.resolveExec(8, "")
		for _, w := range tc.want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("%v: err = %v, want it to contain %s", tc.env, err, w)
			}
		}
	}
}

func TestResolveExecLayout(t *testing.T) {
	home := filepath.Join("h", "me")
	gopath := filepath.Join("g", "p")
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"GOMODCACHE": "mc"}, "mc"},
		{map[string]string{"GOPATH": gopath}, filepath.Join(gopath, "pkg", "mod")},
		{nil, filepath.Join(home, "go", "pkg", "mod")},
	} {
		c, err := parseExec(t, tc.env)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.resolveExec(1, home); err != nil {
			t.Fatal(err)
		}
		if c.exec.layout.Home != home || c.exec.layout.GOMODCACHE != tc.want {
			t.Errorf("env %v: layout %+v, want home %s, GOMODCACHE %s", tc.env, c.exec.layout, home, tc.want)
		}
	}
}
