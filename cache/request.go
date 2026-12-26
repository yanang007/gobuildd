package cache

import (
	"crypto/sha256"
	"errors"
	"io"

	"github.com/yanang007/gobuildd/protocol/gocache"
)

// ActionID identifies a Go build step.
type ActionID [sha256.Size]byte

// OutputID is the SHA-256 hash of output content.
type OutputID [sha256.Size]byte

// ParseActionID copies a raw Go action ID after checking its length.
func ParseActionID(raw []byte) (ActionID, error) {
	if len(raw) != sha256.Size {
		return ActionID{}, gocache.ErrInvalidID
	}
	return ActionID(raw), nil
}

// ParseOutputID copies a raw content hash after checking its length.
func ParseOutputID(raw []byte) (OutputID, error) {
	if len(raw) != sha256.Size {
		return OutputID{}, gocache.ErrInvalidID
	}
	return OutputID(raw), nil
}

// Digest identifies output content and its exact length in bytes.
type Digest struct {
	OutputID OutputID
	Size     int64
}

// NewDigest validates an output ID and size from a protocol boundary.
func NewDigest(raw []byte, size int64) (Digest, error) {
	id, err := ParseOutputID(raw)
	if err != nil {
		return Digest{}, err
	}
	if size < 0 {
		return Digest{}, gocache.ErrVerify
	}
	return Digest{OutputID: id, Size: size}, nil
}

// Digest validates the output ID and size reported in o.
func (o Object) Digest() (Digest, error) { return NewDigest(o.OutputID, o.Size) }

type keyType uint8

const (
	actionKey keyType = iota + 1
	outputKey
)

// GetItem requests one action or output. The zero value is invalid.
type GetItem struct {
	id       [sha256.Size]byte
	key      keyType
	metadata bool
}

// ByAction looks up the current output of id.
func ByAction(id ActionID) GetItem { return GetItem{id: id, key: actionKey} }

// ByOutput looks up id independently of any action.
func ByOutput(id OutputID) GetItem { return GetItem{id: id, key: outputKey} }

// ActionID returns the requested action ID for action lookups.
func (g GetItem) ActionID() (ActionID, bool) { return g.id, g.key == actionKey }

// OutputID returns the requested output ID for output lookups.
func (g GetItem) OutputID() (OutputID, bool) { return g.id, g.key == outputKey }

// Validate distinguishes a missing key from a valid all-zero ID.
func (g GetItem) Validate() error {
	if g.key == 0 {
		return errors.New("cache: missing lookup key")
	}
	return nil
}

// MetadataOnly requests a hit without opening the body.
func (g GetItem) MetadataOnly() GetItem { g.metadata = true; return g }

// WantsBody reports whether the caller expects content on a hit.
func (g GetItem) WantsBody() bool { return !g.metadata }

// PutItem describes one output or action to store. The zero value is invalid.
type PutItem struct {
	kind   gocache.Kind
	action ActionID
	mapped bool
	bind   bool
	digest Digest
	open   func() (io.ReadCloser, error)
}

// PutOutput stores content without creating an action entry.
func PutOutput(d Digest, open func() (io.ReadCloser, error)) PutItem {
	return PutItem{digest: d, open: open}
}

// PutAction stores content and maps id to it.
func PutAction(id ActionID, d Digest, open func() (io.ReadCloser, error)) PutItem {
	return PutItem{digest: d, open: open, action: id, mapped: true}
}

// BindAction maps id to existing content. A missing output yields ErrMiss.
func BindAction(id ActionID, d Digest) PutItem {
	return PutItem{digest: d, action: id, mapped: true, bind: true}
}

// ActionID returns the action ID if this item writes a mapping.
func (p PutItem) ActionID() (ActionID, bool) { return p.action, p.mapped }

// HasBody reports whether the caller supplies content.
func (p PutItem) HasBody() bool { return !p.bind }

// Digest describes the output to store.
func (p PutItem) Digest() Digest { return p.digest }

// WithKind returns a copy with the caller's classification.
func (p PutItem) WithKind(kind gocache.Kind) PutItem { p.kind = kind; return p }

// Kind returns the declared content kind, or an empty string if unknown.
func (p PutItem) Kind() gocache.Kind { return p.kind }

// Validate checks size and opener without opening content.
func (p PutItem) Validate() error {
	if p.digest.Size < 0 {
		return gocache.ErrVerify
	}
	if p.HasBody() && p.open == nil {
		return errors.New("cache: missing body opener")
	}
	return nil
}

// Open opens the body for streaming to the backend.
func (p PutItem) Open() (io.ReadCloser, error) {
	if p.open == nil {
		return nil, errors.New("cache: no body opener")
	}
	body, err := p.open()
	if err == nil && body == nil {
		return nil, errors.New("cache: nil body")
	}
	return body, err
}
