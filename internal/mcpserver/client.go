package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// maxResponse caps what one API call may return to the agent.
const maxResponse = 4 << 20

// client calls the proxy's API.
type client struct {
	base       string
	user, pass string
	http       *http.Client
}

func newClient(p Proxy) (*client, error) {
	tc, err := p.TLS.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("proxy.tls: %w", err)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert // the standard transport
	tr.TLSClientConfig = tc
	return &client{
		base: p.URL, user: p.Username, pass: p.Password,
		http: &http.Client{Timeout: p.Timeout.D(), Transport: tr},
	}, nil
}

// apiError is an answer of the proxy with a status of 400 or more.
type apiError struct {
	Status int
	Msg    string
}

func (e *apiError) Error() string { return fmt.Sprintf("the proxy answered %d: %s", e.Status, e.Msg) }

// do calls the API at path (below /api/v1) and returns the JSON answer.
func (c *client) do(ctx context.Context, method, path string, q url.Values, body any) (json.RawMessage, error) {
	u := c.base + "/api/v1" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.user != "" {
		req.SetBasicAuth(c.user, c.pass)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the proxy at %s does not answer: %w", c.base, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxResponse {
		return nil, fmt.Errorf("the answer is larger than %d MiB: use a smaller limit or a filter", maxResponse>>20)
	}
	if res.StatusCode >= http.StatusBadRequest {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			e.Error = http.StatusText(res.StatusCode)
		}
		return nil, &apiError{res.StatusCode, e.Error}
	}
	if len(raw) == 0 || !json.Valid(raw) {
		return json.Marshal(map[string]string{"answer": string(raw)})
	}
	return raw, nil
}
