package cacheprog_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/protocol/cacheprog"
)

func putStream(n int) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "{\"ID\":1,\"Command\":\"put\",\"BodySize\":%d}\n\n\"", n)
	enc := base64.NewEncoder(base64.StdEncoding, &buf)
	enc.Write(bytes.Repeat([]byte("x"), n))
	enc.Close()
	buf.WriteString("\"\n{\"ID\":2,\"Command\":\"close\"}\n")
	return buf.Bytes()
}

func BenchmarkServePut(b *testing.B) {
	const n = 8 << 20
	data := putStream(n)
	h := &fakeHandler{put: func(_ context.Context, _, _ []byte, size int64, r io.Reader) (string, error) {
		got, e := io.Copy(io.Discard, r)
		if got != size || e != nil {
			b.Errorf("read %d: %v", got, e)
		}
		return "ok", nil
	}}
	b.ReportAllocs()
	b.SetBytes(n)
	b.ResetTimer()
	for range b.N {
		if err := cacheprog.Serve(context.Background(), bytes.NewReader(data), io.Discard, h); err != nil {
			b.Fatal(err)
		}
	}
}

func TestMalformedPutDoesNotReachHandler(t *testing.T) {
	h := &fakeHandler{put: func(context.Context, []byte, []byte, int64, io.Reader) (string, error) {
		t.Error("bad put reached handler")
		return "", nil
	}}
	for _, s := range []string{"AA==AAAA", "AAAA!AAA", "AAA", "===="} {
		data := fmt.Sprintf("{\"ID\":1,\"Command\":\"put\",\"BodySize\":6}\n%q\n", s)
		if err := cacheprog.Serve(context.Background(), strings.NewReader(data), io.Discard, h); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestLargePutDoesNotBlockNextRequest(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	c := serve(t, &fakeHandler{put: func(_ context.Context, _, _ []byte, n int64, r io.Reader) (string, error) {
		close(started)
		<-release
		data, e := io.ReadAll(r)
		if e != nil || !bytes.Equal(data, bytes.Repeat([]byte("x"), int(n))) {
			t.Errorf("corrupt body of %d bytes: %v", len(data), e)
		}
		return "ok", nil
	}})
	c.handshake()
	data := putStream(65537)
	if _, err := c.in.Write(data[:bytes.LastIndexByte(data, '{')]); err != nil {
		t.Fatal(err)
	}
	<-started
	c.sendLine(`{"ID":3,"Command":"get"}`)
	if r := c.read(); r.ID != 3 {
		t.Fatal(r)
	}
	close(release)
	if r := c.read(); r.DiskPath != "ok" {
		t.Fatal(r)
	}
}

func TestImpossiblePutSize(t *testing.T) {
	data := "{\"ID\":1,\"Command\":\"put\",\"BodySize\":9223372036854775807}\n\"YQ==\"\n"
	if err := cacheprog.Serve(context.Background(), strings.NewReader(data), io.Discard, &fakeHandler{}); err == nil {
		t.Fatal("accepted overflowing body size")
	}
}

func TestNegativePutSize(t *testing.T) {
	c := serve(t, &fakeHandler{put: func(context.Context, []byte, []byte, int64, io.Reader) (string, error) {
		t.Error("negative size reached handler")
		return "", nil
	}})
	c.handshake()
	c.sendLine(`{"ID":1,"Command":"put","BodySize":-1}`)
	if r := c.read(); r.Err != "put body is 0 bytes, want -1" {
		t.Fatal(r)
	}
}

func TestTruncatedLargePut(t *testing.T) {
	input := "{\"ID\":1,\"Command\":\"put\",\"BodySize\":1152921504606846976}\n\"" + strings.Repeat("A", 8192)
	if err := cacheprog.Serve(context.Background(), strings.NewReader(input), io.Discard, &fakeHandler{}); err == nil {
		t.Fatal("accepted truncated put")
	}
}
