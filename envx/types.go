package envx

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Duration is a positive time.Duration written as a Go duration ("2s",
// "500ms") or a plain number of seconds ("1.5").
type Duration time.Duration

// UnmarshalText parses text as a positive Duration.
func (d *Duration) UnmarshalText(text []byte) error {
	v := string(text)
	p, err := time.ParseDuration(v)
	if err != nil {
		secs, ferr := strconv.ParseFloat(v, 64)
		if ferr != nil {
			return errors.New("want a duration such as 2s or a number of seconds")
		}
		p = time.Duration(secs * float64(time.Second))
	}
	if p <= 0 {
		return errors.New("must be positive")
	}
	*d = Duration(p)
	return nil
}

// Count is a positive integer, such as a number of items or bytes. Byte
// counts are plain integers (4194304, not 4MiB), like strconv parses them.
type Count int64

// UnmarshalText parses text as a positive Count.
func (c *Count) UnmarshalText(text []byte) error {
	v := string(text)
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return errors.New("want a whole number")
	}
	if n <= 0 {
		return errors.New("must be positive")
	}
	*c = Count(n)
	return nil
}

// Flag is a strict switch: it is on only when set to exactly "1". Every
// other value, "true" and "yes" included, is off, and so is an unset or
// empty variable. Compare Toggle, which is on for most values.
type Flag bool

// UnmarshalText sets f to whether text is exactly "1".
func (f *Flag) UnmarshalText(text []byte) error {
	*f = string(text) == "1"
	return nil
}

// Toggle is a lenient switch: it is on for any non-empty value except "0"
// and "false" (in any case), so "1", "true" and "yes" are all on. An unset
// or empty variable, "0" and "false" are off. Compare Flag, which is on
// only for "1".
type Toggle bool

// UnmarshalText sets t from text.
func (t *Toggle) UnmarshalText(text []byte) error {
	v := string(text)
	*t = Toggle(v != "" && v != "0" && !strings.EqualFold(v, "false"))
	return nil
}

// NameSet is a comma-separated set of names. Surrounding spaces and
// empty entries are ignored.
// The zero value is the empty set.
type NameSet map[string]bool

// UnmarshalText replaces the set with the names in text.
func (s *NameSet) UnmarshalText(text []byte) error {
	var out NameSet
	for name := range strings.SplitSeq(string(text), ",") {
		if name = strings.TrimSpace(name); name != "" {
			if out == nil {
				out = NameSet{}
			}
			out[name] = true
		}
	}
	*s = out
	return nil
}

// Has reports whether name is in the set.
func (s NameSet) Has(name string) bool { return s[name] }
