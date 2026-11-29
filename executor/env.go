package executor

import (
	"fmt"
	"regexp"
	"strings"
)

// EnvNames lists compiler settings transported by the action. GOOS and GOARCH
// are always explicit, even for a native build.
func EnvNames() []string {
	return []string{"GOOS", "GOARCH", "GO386", "GOAMD64", "GOARM", "GOARM64", "GOMIPS", "GOMIPS64", "GOPPC64", "GORISCV64", "GOWASM", "GOEXPERIMENT", "GOFIPS140"}
}

var setting = regexp.MustCompile(`^[A-Za-z0-9.,_+-]{1,256}$`)

func (a Action) Environment() ([]string, error) {
	e := a.Command.Environment
	if len(a.Platform) != 3 || e["GOOS"]+"/"+e["GOARCH"] != a.Platform[Target] ||
		!oneOf(e["GOOS"], "aix android darwin dragonfly freebsd illumos ios js linux netbsd openbsd plan9 solaris wasip1 windows") ||
		!oneOf(e["GOARCH"], "386 amd64 arm arm64 loong64 mips mipsle mips64 mips64le ppc64 ppc64le riscv64 s390x wasm") {
		return nil, fmt.Errorf("invalid target platform")
	}
	var env []string
	for _, k := range EnvNames() {
		if v, ok := e[k]; ok {
			if !setting.MatchString(v) {
				return nil, fmt.Errorf("invalid %s", k)
			}
			env = append(env, k+"="+v)
		}
	}
	if len(env) != len(e) {
		return nil, fmt.Errorf("unsupported compiler environment")
	}
	return env, nil
}

func oneOf(v, choices string) bool {
	return v != "" && !strings.Contains(v, " ") && strings.Contains(" "+choices+" ", " "+v+" ")
}
