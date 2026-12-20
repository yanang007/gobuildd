package warnlog_test

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/yanang007/gobuildd/warnlog"
)

func TestHandlerFormatsWarnings(t *testing.T) {
	var out strings.Builder
	logger := slog.New(warnlog.NewHandler(&out, "mytool: "))
	child := logger.With("tool", "compile").WithGroup("job").With("id", 7)
	child.Info("ignored")
	child.Warn("bad\ninput", "path", "one \"two\"", slog.Group("step", "time", "slow"))
	logger.Error("failed", "time", "later")
	want := "mytool: level=WARN msg=\"bad\\ninput\" tool=compile job.id=7 job.path=\"one \\\"two\\\"\" job.step.time=slow\n" +
		"mytool: level=ERROR msg=failed time=later\n"
	if out.String() != want {
		t.Errorf("log = %q, want %q", out.String(), want)
	}
}

func TestConcurrentDerivedLoggers(t *testing.T) {
	var out strings.Builder
	logger := slog.New(warnlog.NewHandler(&out, "tool: "))
	var wg sync.WaitGroup
	const count = 50
	for i := range count {
		wg.Go(func() { logger.WithGroup("job").With("id", i).Warn("failed") })
	}
	wg.Wait()
	for i := range count {
		line := fmt.Sprintf("tool: level=WARN msg=failed job.id=%d\n", i)
		if strings.Count(out.String(), line) != 1 {
			t.Errorf("want one %q in %q", line, out.String())
		}
	}
}
