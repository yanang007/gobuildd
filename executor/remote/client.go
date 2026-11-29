// Package remote implements executor's HTTP and JSON protocol.
package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/yanang007/gobuildd/executor"
)

// ErrHTTPStatus identifies a request the executor refused at the HTTP layer.
var ErrHTTPStatus = errors.New("unsuccessful HTTP status")

type Client struct {
	base string
	http *http.Client
}

var _ executor.Executor = (*Client)(nil)

func New(base string, client *http.Client) *Client {
	if client == nil {
		client = http.DefaultClient
	}
	// Auth transports attach credentials on every round trip.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{strings.TrimRight(base, "/"), &c}
}

func (c *Client) request(ctx context.Context, method, path string, body io.Reader, size int64, contentType string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	if path == "/exec/execute" {
		req.Header.Set(executor.DiagnosticBlobsHeader, "1")
	}
	req.ContentLength = size
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		resp.Body.Close()
		return nil, fmt.Errorf("executor %s: HTTP %d: %w", method, resp.StatusCode, ErrHTTPStatus)
	}
	return resp.Body, nil
}

func (c *Client) post(ctx context.Context, path string, in, out any) error {
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	body, err := c.request(ctx, "POST", path, bytes.NewReader(data), int64(len(data)), "application/json")
	if err != nil {
		return err
	}
	defer body.Close()
	data, err = io.ReadAll(io.LimitReader(body, executor.MaxMessageBytes+1))
	if err != nil {
		return err
	}
	if len(data) > executor.MaxMessageBytes {
		return fmt.Errorf("executor response too large")
	}
	return json.Unmarshal(data, out)
}

func (c *Client) Execute(ctx context.Context, a executor.Action) (executor.Result, error) {
	var res executor.Result
	req := executor.ExecuteRequest{Action: a}
	if deadline, ok := ctx.Deadline(); ok {
		req.Deadline = &deadline
	}
	err := c.post(ctx, "/exec/execute", req, &res)
	return res, err
}

func (c *Client) FindMissing(ctx context.Context, d []executor.Digest) ([]executor.Digest, error) {
	var res executor.FindMissingResponse
	err := c.post(ctx, "/exec/find-missing", executor.FindMissingRequest{Digests: d}, &res)
	return res.Missing, err
}

func blobPath(d executor.Digest) string {
	return "/exec/blobs/" + d.Hash + "/" + strconv.FormatInt(d.Size, 10)
}

func (c *Client) Upload(ctx context.Context, d executor.Digest, r io.Reader) error {
	if !d.Valid() {
		return fmt.Errorf("invalid upload digest")
	}
	body, err := c.request(ctx, "PUT", blobPath(d), r, d.Size, "application/octet-stream")
	if err != nil {
		return err
	}
	return body.Close()
}

func (c *Client) Download(ctx context.Context, d executor.Digest, w io.Writer) error {
	if !d.Valid() {
		return fmt.Errorf("invalid download digest")
	}
	body, err := c.request(ctx, "GET", blobPath(d), nil, 0, "")
	if err != nil {
		return err
	}
	defer body.Close()
	return d.Verify(w, body)
}
