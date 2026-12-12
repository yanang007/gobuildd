package toolexec

import (
	"errors"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The tests in this file read the Go sources of the local GOROOT and fail when
// the rules ported in respfile.go drift from them. They skip when go or the
// sources are absent.

// goSource returns the path of rel under $(go env GOROOT)/src, skipping the
// test when it cannot be found.
func goSource(t *testing.T, rel string) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go not found: %v", err)
	}
	out, err := exec.Command(goBin, "env", "GOROOT").Output()
	if err != nil {
		t.Skipf("go env GOROOT: %v", err)
	}
	p := filepath.Join(strings.TrimSpace(string(out)), "src", filepath.FromSlash(rel))
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		t.Skipf("Go source %s absent", p)
	} else if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestSyncExecArgLengthLimit checks ExecArgLengthLimit, the threshold of
// both formats and so of the one ForGoVersion picks for the local
// toolchain, against its src/cmd/internal/sys/args.go.
func TestSyncExecArgLengthLimit(t *testing.T) {
	p := goSource(t, "cmd/internal/sys/args.go")
	localFormat(t)
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, p, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}}
	if _, err := (&types.Config{}).Check("cmd/internal/sys", fset, []*ast.File{f}, info); err != nil {
		t.Fatalf("type-check %s: %v", p, err)
	}
	for id, obj := range info.Defs {
		if id.Name != "ExecArgLengthLimit" {
			continue
		}
		c, ok := obj.(*types.Const)
		if !ok {
			t.Fatalf("%s: ExecArgLengthLimit is a %T, not a constant", p, obj)
		}
		got, exact := constant.Int64Val(c.Val())
		if !exact || got != ExecArgLengthLimit {
			t.Errorf("%s: ExecArgLengthLimit = %s, ours = %d", p, c.Val(), ExecArgLengthLimit)
		}
		return
	}
	t.Fatalf("%s: ExecArgLengthLimit not found", p)
}

// localFormat returns the format ForGoVersion picks for the local go's
// `go env GOVERSION`, skipping the test when go cannot report it.
func localFormat(t *testing.T) Format {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go not found: %v", err)
	}
	out, err := exec.Command(goBin, "env", "GOVERSION").Output()
	if err != nil {
		t.Skipf("go env GOVERSION: %v", err)
	}
	v := strings.TrimSpace(string(out))
	f, err := ForGoVersion(v)
	if err != nil {
		t.Fatalf("local go version: %v", err)
	}
	t.Logf("local %s uses the %s format", v, f.Name())
	return f
}

// formatTools returns the ported tool list of f.
func formatTools(f Format) []string {
	if f == GCCFormat {
		return gccFormatTools
	}
	return lineFormatTools
}

// TestSyncResponseFileTools checks the tool list of the format ForGoVersion
// picks for the local toolchain against the case list of useResponseFile in
// its src/cmd/go/internal/work/exec.go.
func TestSyncResponseFileTools(t *testing.T) {
	p := goSource(t, "cmd/go/internal/work/exec.go")
	format := localFormat(t)
	f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var fn *ast.FuncDecl
	for _, d := range f.Decls {
		if d, ok := d.(*ast.FuncDecl); ok && d.Recv == nil && d.Name.Name == "useResponseFile" {
			fn = d
		}
	}
	if fn == nil {
		t.Fatalf("%s: useResponseFile not found", p)
	}

	// Collect the string cases of every switch in the function; there is
	// exactly one, on prog.
	var tools []string
	switches := 0
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		switches++
		for _, s := range sw.Body.List {
			for _, e := range s.(*ast.CaseClause).List {
				lit, ok := e.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Errorf("%s: useResponseFile has a non-string case %T", p, e)
					continue
				}
				v, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				tools = append(tools, v)
			}
		}
		return true
	})
	if switches != 1 {
		t.Fatalf("%s: useResponseFile has %d switch statements, want 1; re-port it", p, switches)
	}
	got, ours := slices.Sorted(slices.Values(tools)), slices.Sorted(slices.Values(formatTools(format)))
	if !slices.Equal(got, ours) {
		t.Errorf("%s: useResponseFile tools = %q, %s format = %q", p, got, format.Name(), ours)
	}
}
