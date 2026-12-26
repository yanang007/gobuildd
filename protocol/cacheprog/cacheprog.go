// Package cacheprog implements the child side of go's GOCACHEPROG protocol
// (cmd/go/internal/cacheprog, Go 1.24+). Serve runs the request loop over a
// reader and a writer and hands each request to a Handler. It knows nothing
// about where objects are stored.
//
// The API is unstable: it may change in any release, and the package may
// move to its own module.
package cacheprog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"time"
)

// ErrMiss is returned by Handler.Get when the action ID is not cached.
var ErrMiss = errors.New("cacheprog: miss")

// Entry is a cache hit as reported to go.
type Entry struct {
	OutputID []byte
	Size     int64
	Time     time.Time // when the object entered the cache
	DiskPath string    // file holding the content; must exist until close
}

// Handler serves the requests of one session. Get and Put may be called
// concurrently.
type Handler interface {
	// Get looks up actionID, returning ErrMiss when it is not cached.
	Get(ctx context.Context, actionID []byte) (Entry, error)
	// Put stores size bytes read from body under actionID and returns the
	// file that now holds them.
	Put(ctx context.Context, actionID, outputID []byte, size int64, body io.Reader) (diskPath string, err error)
	// Close is called on the close request, after every in-flight Get and
	// Put has returned. Its response is sent only once Close returns.
	Close(ctx context.Context) error
}

// request mirrors cmd/go/internal/cacheprog.Request.
type request struct {
	ID       int64
	Command  string
	ActionID []byte `json:",omitempty"`
	OutputID []byte `json:",omitempty"`
	BodySize int64  `json:",omitempty"`
}

// response mirrors cmd/go/internal/cacheprog.Response.
type response struct {
	ID            int64
	Err           string     `json:",omitempty"`
	KnownCommands []string   `json:",omitempty"`
	Miss          bool       `json:",omitempty"`
	OutputID      []byte     `json:",omitempty"`
	Size          int64      `json:",omitempty"`
	Time          *time.Time `json:",omitempty"`
	DiskPath      string     `json:",omitempty"`
}

// Serve runs one go command's session: it announces the known commands,
// then answers requests from in on out until close or EOF. Requests other
// than close are answered concurrently, in any order. Serve returns only
// after every in-flight request has been answered. On EOF it returns nil
// without calling Handler.Close.
func Serve(ctx context.Context, in io.Reader, out io.Writer, h Handler) error {
	return Options{}.Serve(ctx, in, out, h)
}

// Options configures a cache program session.
type Options struct {
	// WriteBufferBytes bounds the buffer used when copying a decoded put
	// body with io.Copy. A nonpositive value disables buffering.
	WriteBufferBytes int
}

// Serve runs the same request loop as Serve with the given options.
func (opts Options) Serve(ctx context.Context, in io.Reader, out io.Writer, h Handler) error {
	w := &writer{bw: bufio.NewWriter(out)}
	w.enc = json.NewEncoder(w.bw)
	if err := w.send(response{KnownCommands: []string{"get", "put", "close"}}); err != nil {
		return err
	}

	br := bufio.NewReader(in)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		var req request
		if err := readHeader(br, &req); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("gobuildd: reading request: %w", err)
		}
		var body io.Reader = bytes.NewReader(nil)
		if req.Command == "put" && req.BodySize != 0 {
			r, n, err := readBody(br, req.BodySize, opts.WriteBufferBytes)
			if err != nil {
				return fmt.Errorf("gobuildd: reading put body: %w", err)
			}
			if n != req.BodySize {
				if err := w.send(response{ID: req.ID, Err: fmt.Sprintf("put body is %d bytes, want %d", n, req.BodySize)}); err != nil {
					return err
				}
				continue
			}
			body = r
		}
		if req.Command == "close" {
			wg.Wait() // finish in-flight requests before acknowledging
			r := response{ID: req.ID}
			if err := h.Close(ctx); err != nil {
				r.Err = err.Error()
			}
			return w.send(r)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = w.send(handle(ctx, h, req, body))
		}()
	}
}

func handle(ctx context.Context, h Handler, req request, body io.Reader) response {
	switch req.Command {
	case "put":
		path, err := h.Put(ctx, req.ActionID, req.OutputID, req.BodySize, body)
		if err != nil {
			return response{ID: req.ID, Err: err.Error()}
		}
		return response{ID: req.ID, DiskPath: path}
	case "get":
		e, err := h.Get(ctx, req.ActionID)
		if errors.Is(err, ErrMiss) {
			return response{ID: req.ID, Miss: true}
		}
		if err != nil {
			return response{ID: req.ID, Err: err.Error()}
		}
		return response{ID: req.ID, OutputID: e.OutputID, Size: e.Size, Time: &e.Time, DiskPath: e.DiskPath}
	default:
		return response{ID: req.ID, Err: fmt.Sprintf("unknown command %q", req.Command)}
	}
}

// Go writes one JSON value per line and may insert blank lines after headers.
// Keep the JSON decoder away from bodies so it cannot retain a large token.
func readHeader(br *bufio.Reader, req *request) error {
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			return json.Unmarshal(line, req)
		}
		if err != nil {
			return err
		}
	}
}

// Go writes a quoted standard Base64 string without JSON escapes. Keep each
// encoded byte once until the handler finishes. Allocate in bounded chunks so
// even a truncated request with a huge advertised size cannot exhaust memory.
func readBody(br *bufio.Reader, size int64, writeBufferBytes int) (io.Reader, int64, error) {
	if size < 0 {
		return nil, 0, nil
	}
	if size > int64((math.MaxInt-4)/4*3) {
		return nil, 0, errors.New("put body too large")
	}
	for {
		c, err := br.ReadByte()
		if err != nil {
			return nil, 0, io.ErrUnexpectedEOF
		}
		if c == '"' {
			break
		}
		if c != ' ' && c != '\r' && c != '\n' && c != '\t' {
			return nil, 0, errors.New("expected quoted base64")
		}
	}

	const chunkSize = 8 << 20
	expected := base64.StdEncoding.EncodedLen(int(size))
	var chunks []io.Reader
	var buf []byte
	total, pad := 0, 0
	for {
		part, err := br.ReadSlice('"')
		if err == nil {
			part = part[:len(part)-1]
		} else if err != bufio.ErrBufferFull {
			return nil, 0, io.ErrUnexpectedEOF
		}
		// Check the alphabet and padding before dispatch. An existing output
		// may let the handler succeed without ever reading the body.
		for i, c := range part {
			if c == '=' {
				pad++
				if pad <= 2 {
					continue
				}
			}
			if pad != 0 || !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/') {
				return nil, 0, base64.CorruptInputError(total + i)
			}
		}
		for len(part) > 0 {
			if len(buf) == cap(buf) {
				if len(buf) > 0 {
					chunks = append(chunks, bytes.NewReader(buf))
				}
				buf = make([]byte, 0, min(chunkSize, max(expected-total, len(part))))
			}
			n := min(cap(buf)-len(buf), len(part))
			buf = append(buf, part[:n]...)
			total += n
			part = part[n:]
		}
		if err == nil {
			break
		}
	}
	tail, err := br.ReadBytes('\n')
	if err != nil && err != io.EOF {
		return nil, 0, err
	}
	if len(bytes.TrimSpace(tail)) != 0 || total%4 != 0 {
		return nil, 0, errors.New("invalid base64 string")
	}
	var encoded io.Reader = bytes.NewReader(buf)
	if len(chunks) > 0 {
		encoded = io.MultiReader(append(chunks, encoded)...)
	}
	n := base64.StdEncoding.DecodedLen(total) - pad
	decoder := base64.NewDecoder(base64.StdEncoding, encoded)
	if writeBufferBytes > 0 && n > 1024 {
		decoder = bufferedDecoder{Reader: decoder, size: min(n, writeBufferBytes)}
	}
	return decoder, int64(n), nil
}

// The base64 decoder returns at most 768 bytes per read. Keep prefix reads
// lazy and batch writes only when io.Copy consumes the remaining body.
type bufferedDecoder struct {
	io.Reader
	size int
}

func (d bufferedDecoder) WriteTo(w io.Writer) (int64, error) {
	// Hide ReaderFrom so bufio cannot delegate small writes to the destination.
	bw := bufio.NewWriterSize(struct{ io.Writer }{w}, d.size)
	n, err := bw.ReadFrom(d.Reader)
	if err == nil {
		err = bw.Flush()
	}
	return n - int64(bw.Buffered()), err
}

// writer serialises responses; each is one flushed line.
type writer struct {
	mu  sync.Mutex
	bw  *bufio.Writer
	enc *json.Encoder
}

func (w *writer) send(r response) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.enc.Encode(r); err != nil {
		return err
	}
	return w.bw.Flush()
}
