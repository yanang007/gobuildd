package toolexec_test

import (
	"io"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/toolexec"
)

// viewErrHook records the compile view error it reads in Before and After.
type viewErrHook struct{ errs *[]error }

func (h viewErrHook) Before(ev toolexec.Event) error { h.read(ev); return nil }

func (h viewErrHook) After(ev toolexec.Event, _ toolexec.Result) error { h.read(ev); return nil }

func (h viewErrHook) read(ev toolexec.Event) {
	_, err := ev.Compile()
	*h.errs = append(*h.errs, err)
}

// TestRunSharesOneCompileParseWithDispatchAndHooks checks that Run parses
// the invocation once and that every copy it hands to dispatch and the
// hooks shares the cached compile view. Compile caches the parse error, so
// a second parse would show up as a different error value.
func TestRunSharesOneCompileParseWithDispatchAndHooks(t *testing.T) {
	args := []string{"compile", "-newflag", "-o", "x.a", "-p", "p", "a.go"}
	for _, trace := range []bool{false, true} {
		var errs []error
		hook := viewErrHook{&errs}
		opts := toolexec.Options{
			Trace: trace,
			Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard,
			Env: []string{"TOOLEXEC_IMPORTPATH=p"},
			Dispatch: func(ev *toolexec.Event, _ []string, _, _ io.Writer) (bool, int, string) {
				for range 2 {
					_, err := ev.Compile()
					errs = append(errs, err)
				}
				return true, 0, "remote"
			},
		}
		want := 2
		if trace {
			opts.Hooks = []toolexec.Hook{hook, hook}
			want += 4
		}
		if code := toolexec.Run(args, opts); code != 0 {
			t.Fatalf("trace=%v: exit %d, want 0 from the dispatcher", trace, code)
		}
		if len(errs) != want {
			t.Fatalf("trace=%v: compile view read %d times, want %d", trace, len(errs), want)
		}
		for i, err := range errs {
			if err == nil {
				t.Fatalf("trace=%v: read %d: Compile() error = nil, want the unknown-flag error", trace, i)
			}
			if err != errs[0] {
				t.Errorf("trace=%v: read %d got error %p (%v), read 0 got %p: the arguments were parsed more than once", trace, i, err, err, errs[0])
			}
		}
	}
}
