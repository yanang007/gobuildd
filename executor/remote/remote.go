// Package remote is an executor.Executor over HTTP + JSON with REAPI-shaped
// messages (ADR 0010): find missing blobs, upload blob, execute, download
// blob. The protocol is defined once in the executor package.
//
// The API is unstable: it may change in any release.
package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/wire"
)

// Client is an executor.Executor that talks to a gobuildd-server executor.
type Client struct {
	// DisableCacheRefs keeps compiled archives in scratch storage only.
	DisableCacheRefs bool
	base             string // base URL, no trailing slash
	token            string
	http             *http.Client
}

var _ executor.Executor = (*Client)(nil)

// New returns a Client for the executor at baseURL, authenticating with
// token (empty for none). A non-nil hc is used as the base transport.
func New(baseURL, token string, hc *http.Client) *Client {
	base := http.DefaultTransport
	if hc != nil && hc.Transport != nil {
		base = hc.Transport
	}
	client := &http.Client{Transport: wire.BearerTransport(token, base)}
	if hc != nil {
		client.Timeout = hc.Timeout
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), token: token, http: client}
}

// Missing asks the server which digests it does not have.
func (c *Client) Missing(ctx context.Context, digests []executor.Digest) ([]executor.Digest, error) {
	req := executor.MissingRequest{Digests: make([]string, len(digests))}
	for i, d := range digests {
		req.Digests[i] = executor.EncodeDigest(d)
	}
	var resp executor.MissingResponse
	if err := c.postJSON(ctx, executor.RouteMissing, req, &resp); err != nil {
		return nil, err
	}
	out := make([]executor.Digest, 0, len(resp.Missing))
	for _, s := range resp.Missing {
		d, err := executor.DecodeDigest(s)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// Upload stores exactly size bytes under digest.
func (c *Client) Upload(ctx context.Context, digest executor.Digest, size int64, r io.Reader) error {
	if size < 0 {
		return fmt.Errorf("upload: negative size %d", size)
	}
	url := c.base + "/exec/blob/" + executor.EncodeDigest(digest)
	body := io.NopCloser(r)
	if size == 0 {
		// With a non-nil reader net/http treats a zero length as unknown.
		body = http.NoBody
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPut, url, body)
	if err != nil {
		return err
	}
	httpReq.ContentLength = size
	httpReq.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.http.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return statusError("upload", resp)
	}
	io.Copy(io.Discard, resp.Body)
	return nil
}

// Execute runs an action and returns its result.
func (c *Client) Execute(ctx context.Context, action executor.Action) (executor.Result, error) {
	req := executor.ExecuteRequest{
		AcceptCacheRef:    !c.DisableCacheRefs,
		Command:           action.Command,
		Env:               action.Env,
		Outputs:           action.Outputs,
		Toolchain:         action.Toolchain,
		Platform:          action.Platform,
		TimeoutMillis:     action.Timeout.Milliseconds(),
		QueueTimeoutNanos: action.QueueTimeout.Nanoseconds(),
	}
	for _, f := range action.Inputs {
		req.Inputs = append(req.Inputs, executor.WireFile{
			Path:   f.Path,
			Digest: executor.EncodeDigest(f.Digest),
			Size:   f.Size,
		})
	}
	var resp executor.ExecuteResponse
	if err := c.postJSON(ctx, executor.RouteExecute, req, &resp); err != nil {
		return executor.Result{}, err
	}
	res := executor.Result{
		Status:   resp.Status,
		Fallback: resp.Fallback,
		Message:  resp.Message,
		ExitCode: resp.ExitCode,
		Stdout:   resp.Stdout,
		Stderr:   resp.Stderr,
	}
	if len(resp.Outputs) > 0 {
		res.Outputs = make(map[string][]byte, len(resp.Outputs))
		for _, f := range resp.Outputs {
			dg, err := executor.DecodeDigest(f.Digest)
			if err != nil {
				return executor.Result{}, err
			}
			body, err := c.download(ctx, dg, f.Queries)
			if err != nil {
				return executor.Result{}, err
			}
			res.Outputs[f.Path] = body
		}
	}
	return res, nil
}

// download fetches one output blob and checks its digest.
func (c *Client) download(ctx context.Context, dg executor.Digest, queries []executor.Query) ([]byte, error) {
	endpoint := c.base + "/exec/blob/" + executor.EncodeDigest(dg)
	if len(queries) > 0 {
		// url.Values.Encode sorts keys. Preserve the order supplied by the executor.
		pairs := make([]string, len(queries))
		for i, q := range queries {
			pairs[i] = url.QueryEscape(q.Key) + "=" + url.QueryEscape(q.Value)
		}
		endpoint += "?" + strings.Join(pairs, "&")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError("download", resp)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if got := executor.ComputeDigest(body); !bytes.Equal(got, dg) {
		return nil, fmt.Errorf("download: output digest %s does not match %s",
			executor.EncodeDigest(got), executor.EncodeDigest(dg))
	}
	return body, nil
}

// postJSON posts req as JSON to the route's path and decodes the response.
func (c *Client) postJSON(ctx context.Context, route string, req, resp any) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	_, path, _ := strings.Cut(route, " ")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpResp, err := c.http.Do(httpReq)
	if err != nil {
		return err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusOK {
		return statusError(path, httpResp)
	}
	return json.NewDecoder(httpResp.Body).Decode(resp)
}

// statusError reads a short body and returns an error naming the status.
func statusError(what string, resp *http.Response) error {
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("%s: %s: %s", what, resp.Status, strings.TrimSpace(string(msg)))
}
