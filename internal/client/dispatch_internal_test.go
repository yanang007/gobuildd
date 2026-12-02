package client

import (
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/dispatch"
)

func TestProgDispatchSpoolOff(t *testing.T) {
	if spool, err := progDispatchSpool(nil); spool != "" || err != nil {
		t.Errorf("unset: spool = %q, err = %v, want none", spool, err)
	}
	for _, v := range []string{"", " ", "none", " none ", " , "} {
		spool, err := progDispatchSpool([]string{dispatch.PackagesEnv + "=" + v})
		if spool != "" || err != nil {
			t.Errorf("packages %q: spool = %q, err = %v, want none", v, spool, err)
		}
	}
}

func TestProgDispatchSpoolOn(t *testing.T) {
	spool, err := progDispatchSpool([]string{dispatch.PackagesEnv + "=^example/"})
	if spool == "" || err != nil {
		t.Errorf("spool = %q, err = %v, want a spool path", spool, err)
	}
}

func TestProgDispatchSpoolRejectsABadPackageRule(t *testing.T) {
	_, err := progDispatchSpool([]string{dispatch.PackagesEnv + "=^example/,![bad"})
	if err == nil || !strings.Contains(err.Error(), dispatch.PackagesEnv) || !strings.Contains(err.Error(), "![bad") {
		t.Errorf("err = %v, want one naming %s and ![bad", err, dispatch.PackagesEnv)
	}
}
