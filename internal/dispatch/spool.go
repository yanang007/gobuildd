package dispatch

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The dispatch spool carries one record per dispatch decision from the
// toolexec processes of a go command to its `gobuildd prog`, which prints
// them in its stats line at exit (ADR 0010). Both are children of the same
// go process, so the spool is named by go's PID. prog creates it at start
// and removes it at exit; toolexec only appends to an existing spool, so
// records are dropped when no prog is running.

// SpoolPath is the spool of the go command with process ID goPID.
func SpoolPath(goPID int) string {
	return filepath.Join(os.TempDir(), "gobuildd-dispatch", strconv.Itoa(goPID)+".log")
}

// CreateSpool creates an empty spool at path, replacing a stale one.
func CreateSpool(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	return os.WriteFile(path, nil, 0o666)
}

// AppendRecord appends a decision ("remote" or "fallback:<reason>") to the
// spool at path. It does nothing when the spool does not exist.
func AppendRecord(path, decision string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// One short write per record, so records of concurrent tools do not
	// interleave.
	_, err = f.WriteString(strings.ReplaceAll(decision, "\n", " ") + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Summary counts the decisions of one go command.
type Summary struct {
	Remote    int
	Fallbacks map[string]int // reason -> count
}

// ReadSpool reads and removes the spool at path.
func ReadSpool(path string) (Summary, error) {
	s := Summary{Fallbacks: map[string]int{}}
	f, err := os.Open(path)
	if err != nil {
		return s, err
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		switch line := sc.Text(); {
		case line == "remote":
			s.Remote++
		case strings.HasPrefix(line, "fallback:"):
			s.Fallbacks[strings.TrimPrefix(line, "fallback:")]++
		}
	}
	err = sc.Err()
	f.Close()
	if rerr := os.Remove(path); err == nil {
		err = rerr
	}
	return s, err
}

// String formats s for the stats line: "dispatch=12 fallback=3(reason)" with
// one reason, or "fallback=5(a=3,b=2)" with several, most frequent first.
func (s Summary) String() string {
	total := 0
	reasons := make([]string, 0, len(s.Fallbacks))
	for r, n := range s.Fallbacks {
		total += n
		reasons = append(reasons, r)
	}
	sort.Slice(reasons, func(i, j int) bool {
		a, b := s.Fallbacks[reasons[i]], s.Fallbacks[reasons[j]]
		return a > b || a == b && reasons[i] < reasons[j]
	})
	out := fmt.Sprintf("dispatch=%d fallback=%d", s.Remote, total)
	switch len(reasons) {
	case 0:
	case 1:
		out += "(" + reasons[0] + ")"
	default:
		parts := make([]string, len(reasons))
		for i, r := range reasons {
			parts[i] = fmt.Sprintf("%s=%d", r, s.Fallbacks[r])
		}
		out += "(" + strings.Join(parts, ",") + ")"
	}
	return out
}
