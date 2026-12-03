package toolexec_test

import (
	"sync"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

var viewArgs = []string{toolDir + "compile.exe", "-o", "x.a", "-trimpath", "a=>b", "-p", "p", "a.go"}

func TestCompileViewIsLazyAndSharedByCopies(t *testing.T) {
	start := toolexec.CompileParses()
	ev := toolexec.Parse(viewArgs, "p")
	if n := toolexec.CompileParses() - start; n != 0 {
		t.Fatalf("Parse parsed the compile view %d times, want 0 before first use", n)
	}
	clone := ev.Clone()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := ev
			if i%2 == 1 {
				e = clone
			}
			if c, err := e.Compile(); err != nil || c.Output != "x.a" {
				t.Errorf("Compile() = %+v, %v", c, err)
			}
		}()
	}
	wg.Wait()
	if n := toolexec.CompileParses() - start; n != 1 {
		t.Errorf("compile view parsed %d times across copies, want 1", n)
	}
}

// benchArgs is a go1.25.12 compile invocation, as in TestParseCompile.
var benchArgs = []string{toolDir + "compile.exe",
	"-o", `$WORK\b002\_pkg_.a`, "-trimpath", `$WORK\b002=>`, "-p", "example.com/fixture/greet",
	"-lang=go1.25", "-buildid", "kmVfBRelyfAye65gObxe/kmVfBRelyfAye65gObxe", "-goversion", "go1.25.12",
	"-c=4", "-nolocalimports", "-importcfg", `$WORK\b002\importcfg`, "-pack", `C:\src\greet\greet.go`}

func BenchmarkParse(b *testing.B) {
	b.Run("header", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			toolexec.Parse(benchArgs, "example.com/fixture/greet")
		}
	})
	b.Run("compile_view", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ev := toolexec.Parse(benchArgs, "example.com/fixture/greet")
			if _, err := ev.Compile(); err != nil {
				b.Fatal(err)
			}
		}
	})
}
