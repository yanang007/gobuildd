package conf

import (
	"strings"

	"github.com/yanang007/gobuildd/internal/wire"
)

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

// NameSet is a comma-separated set of names, such as the skip keys of
// GOBUILDD_TRACE_SKIP. Surrounding spaces and empty entries are ignored.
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

// NodeTag is a node tag sent to the server, valid as wire.ValidNodeTag
// checks it.
type NodeTag string

// UnmarshalText sets t from text, rejecting a tag wire.ValidNodeTag refuses.
func (t *NodeTag) UnmarshalText(text []byte) error {
	if err := wire.ValidNodeTag(string(text)); err != nil {
		return err
	}
	*t = NodeTag(text)
	return nil
}
