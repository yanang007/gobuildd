package dispatch

import (
	"path/filepath"
	"testing"
)

func TestSpoolCountsDecisions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "123.log")
	if err := AppendRecord(path, "remote"); err != nil {
		t.Fatal(err)
	}
	if err := CreateSpool(path); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"remote", "remote", "fallback:no_toolchain:go1.25.12", "remote", "fallback:exec_failed", "fallback:no_toolchain:go1.25.12"} {
		if err := AppendRecord(path, d); err != nil {
			t.Fatal(err)
		}
	}
	sum, err := ReadSpool(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sum.String(), "dispatch=3 fallback=3(no_toolchain:go1.25.12=2,exec_failed=1)"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if err := AppendRecord(path, "remote"); err != nil {
		t.Fatalf("append after removal: %v", err)
	}
	if _, err := ReadSpool(path); err == nil {
		t.Error("a record without a spool must be dropped, not create one")
	}
}

func TestSummaryWithOneReason(t *testing.T) {
	s := Summary{Remote: 12, Fallbacks: map[string]int{"no_toolchain:go1.25.12": 3}}
	if got, want := s.String(), "dispatch=12 fallback=3(no_toolchain:go1.25.12)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := (Summary{}).String(); got != "dispatch=0 fallback=0" {
		t.Errorf("empty summary = %q", got)
	}
}
