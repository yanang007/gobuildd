package toolexec

import (
	"fmt"
	"go/version"
	"strings"
)

// GoVersion identifies the Go release that reads or writes a response file.
type GoVersion struct {
	release string
}

// UnmarshalText accepts cmd/go's GOVERSION and the Go version embedded in
// a tool binary. Development builds may name a release or just a revision.
func (v *GoVersion) UnmarshalText(text []byte) error {
	fields := strings.Fields(string(text))
	if len(fields) == 0 {
		return fmt.Errorf("empty Go version")
	}
	name := fields[0]
	if name == "devel" {
		if len(fields) == 1 || strings.HasPrefix(fields[1], "+") {
			v.release = "devel"
			return nil
		}
		name = fields[1]
	} else if len(fields) > 1 && !strings.HasPrefix(fields[1], "X:") {
		return fmt.Errorf("invalid Go version %q", text)
	}
	// go/version allows arbitrary prerelease names. The Go toolchain
	// uses beta and rc.
	base, _, _ := strings.Cut(name, "-")
	kind := strings.Trim(strings.TrimPrefix(base, "go"), "0123456789.")
	release := version.Lang(name)
	if release == "" || (kind != "" && kind != "rc" && kind != "beta") {
		return fmt.Errorf("invalid Go version %q", text)
	}
	v.release = release
	return nil
}

// Format returns the release's response file format. A development tip
// without a release uses the newest format. The zero value has no format.
func (v GoVersion) Format() Format {
	switch {
	case v.release == "":
		return nil
	case v.release == "devel" || version.Compare(v.release, "go1.27") >= 0:
		return GCCFormat
	default:
		return LineFormat
	}
}

// ForGoVersion returns the response file format for a Go version string.
func ForGoVersion(s string) (Format, error) {
	var v GoVersion
	if err := v.UnmarshalText([]byte(s)); err != nil {
		return nil, err
	}
	return v.Format(), nil
}
