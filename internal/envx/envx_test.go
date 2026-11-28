package envx_test

import (
	"runtime"
	"testing"

	"github.com/yanang007/gobuildd/internal/envx"
)

func TestLookupReturnsTheLastValue(t *testing.T) {
	env := []string{"A=1", "B=x", "A=2", "NOEQUALS"}
	if v, ok := envx.Lookup(env, "A"); v != "2" || !ok {
		t.Errorf("A = %q, %v; want 2, true", v, ok)
	}
	if v, ok := envx.Lookup(env, "C"); v != "" || ok {
		t.Errorf("C = %q, %v; want unset", v, ok)
	}
	if v, ok := envx.Lookup([]string{"E="}, "E"); v != "" || !ok {
		t.Errorf("E = %q, %v; want set and empty", v, ok)
	}
	if got := envx.Get(env, "A"); got != "2" {
		t.Errorf("Get A = %q, want 2", got)
	}
}

func TestLookupFoldsCaseOnlyOnWindows(t *testing.T) {
	v, ok := envx.Lookup([]string{"Path=a", "PATH=b", "path=c"}, "PATH")
	want := "b"
	if runtime.GOOS == "windows" {
		want = "c"
	}
	if v != want || !ok {
		t.Errorf("PATH = %q, %v; want %q on %s", v, ok, want, runtime.GOOS)
	}
}

func TestMapResolvesKeysAsLookupDoes(t *testing.T) {
	m := envx.Map([]string{"A=1", "Gobuildd_X=lower", "GOBUILDD_X=upper", "A=2"})
	if m["A"] != "2" {
		t.Errorf("A = %q, want the last value 2", m["A"])
	}
	want := "upper"
	if runtime.GOOS == "windows" {
		want = "upper" // both spellings are one key; the last wins
		if _, ok := m["Gobuildd_X"]; ok {
			t.Errorf("Map kept a second spelling of GOBUILDD_X: %v", m)
		}
	} else if m["Gobuildd_X"] != "lower" {
		t.Errorf("Gobuildd_X = %q, want its own value off Windows", m["Gobuildd_X"])
	}
	if m["GOBUILDD_X"] != want {
		t.Errorf("GOBUILDD_X = %q, want %q", m["GOBUILDD_X"], want)
	}
	if v := envx.Map([]string{"gobuildd_y=v"})["GOBUILDD_Y"]; (v == "v") != (runtime.GOOS == "windows") {
		t.Errorf("GOBUILDD_Y = %q from gobuildd_y on %s", v, runtime.GOOS)
	}
}
