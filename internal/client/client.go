package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ostrakon-app/ostra/internal/apiclient"
)

// ExitTimeout is the exit code of a request that timed out.
const ExitTimeout = 7

// ErrTimeout wraps request failures caused by the timeout or connect timeout.
var ErrTimeout = errors.New("request timed out")

// Client is the ostra HTTP client.
type Client struct {
	baseURL    string
	auth       *AuthResolver
	tokenStore *TokenStore
	http       *http.Client
	userAgent  string
	used       atomic.Bool
}

// New creates a new ostra client.
func New(baseURL string, auth *AuthResolver) *Client {
	return &Client{
		baseURL: baseURL,
		auth:    auth,
		http:    &http.Client{},
	}
}

// Used reports whether the client sent at least one request.
func (c *Client) Used() bool { return c.used.Load() }

// WithTimeouts bounds the whole request (timeout) and the TCP dial plus TLS
// handshake (connect). Zero disables the corresponding bound.
func (c *Client) WithTimeouts(timeout, connect time.Duration) *Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: connect, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = connect
	c.http = &http.Client{Timeout: timeout, Transport: tr}
	return c
}

// WithoutRedirects makes a 3xx answer the response instead of following it: Go
// forwards custom headers such as X-API-Key to the host it is redirected to.
func (c *Client) WithoutRedirects() *Client {
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

// WithUserAgent sets the User-Agent header of every request the client sends.
func (c *Client) WithUserAgent(ua string) *Client {
	c.userAgent = ua
	return c
}

// UserAgent builds the User-Agent ostra sends: ostra/<version> (<OS>; <arch>).
// A leading "v" of the version is dropped.
func UserAgent(version string) string {
	return fmt.Sprintf("ostra/%s (%s; %s)", strings.TrimPrefix(version, "v"), runtime.GOOS, runtime.GOARCH)
}

// WithTokenStore attaches a token store used to persist tokens after an
// automatic refresh. Without it, expired tokens are sent as-is.
func (c *Client) WithTokenStore(store *TokenStore) *Client {
	c.tokenStore = store
	return c
}

// RequireJWT returns an error when the resolved auth method is an API key.
// JWT-only endpoints reject API keys server-side; callers can fail locally
// before sending a request that would come back as a 403.
func (c *Client) RequireJWT() error {
	if c.auth == nil {
		return nil
	}
	return c.auth.RequireJWT()
}

// Response wraps an HTTP response with status code.
type Response struct {
	StatusCode int
	Body       []byte
}

// OK reports whether the status is 2xx (event ingestion answers 202).
func (r *Response) OK() bool {
	return r.StatusCode >= 200 && r.StatusCode < 300
}

// Get performs a GET request. query can be nil.
func (c *Client) Get(path string, query map[string]string, out interface{}) (*Response, error) {
	return c.do("GET", path, query, nil, out)
}

// Post performs a POST request.
func (c *Client) Post(path string, body interface{}, out interface{}) (*Response, error) {
	return c.do("POST", path, nil, body, out)
}

// Patch performs a PATCH request.
func (c *Client) Patch(path string, body interface{}, out interface{}) (*Response, error) {
	return c.do("PATCH", path, nil, body, out)
}

// Delete performs a DELETE request.
func (c *Client) Delete(path string, body interface{}, out interface{}) (*Response, error) {
	return c.do("DELETE", path, nil, body, out)
}

func (c *Client) do(method, path string, query map[string]string, body interface{}, out interface{}) (*Response, error) {
	// Refresh an expired JWT before sending the request. A failed refresh is
	// ignored so the server surfaces the auth error as before; a refresh whose
	// tokens cannot be persisted is returned, since silently dropping them would
	// lock the user out on the next invocation.
	if err := c.refreshIfNeeded(context.Background()); err != nil {
		return nil, err
	}
	return c.doOnce(context.Background(), method, path, query, body, out, true)
}

// doOnce performs a single request. applyAuth controls whether the resolved
// auth method is attached; the refresh request itself runs unauthenticated.
func (c *Client) doOnce(ctx context.Context, method, path string, query map[string]string, body interface{}, out interface{}, applyAuth bool) (*Response, error) {
	c.used.Store(true)
	u, err := c.buildURL(path, query)
	if err != nil {
		return nil, err
	}

	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal body: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, u, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	c.setUserAgent(req)

	if applyAuth {
		c.setAuth(req)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		if isTimeout(err) {
			return nil, fmt.Errorf("%w: %w", ErrTimeout, err)
		}
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		if isTimeout(err) {
			return nil, fmt.Errorf("%w: %w", ErrTimeout, err)
		}
		return nil, fmt.Errorf("read response: %w", err)
	}

	result := &Response{
		StatusCode: resp.StatusCode,
		Body:       respBody,
	}

	if out != nil && len(respBody) > 0 {
		if err := json.Unmarshal(respBody, out); err != nil && result.OK() {
			return result, fmt.Errorf("decode response: %w", err)
		}
		// A non-2xx body is an error object: it does not fit the success type
		// (a list for instance). The caller reads it from result.Body.
	}

	return result, nil
}

// Do sends a request built by the generated apiclient (it implements its
// HttpRequestDoer): it refreshes an expired JWT, attaches the resolved auth
// method and maps timeouts like the hand-written helpers above.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	c.used.Store(true)
	if err := c.refreshIfNeeded(req.Context()); err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	c.setUserAgent(req)
	c.setAuth(req)

	resp, err := c.http.Do(req)
	if err != nil {
		if isTimeout(err) {
			return nil, fmt.Errorf("%w: %w", ErrTimeout, err)
		}
		return nil, fmt.Errorf("request failed: %w", err)
	}
	return resp, nil
}

// Read drains the response of a generated apiclient call into a Response. A 2xx
// body is decoded into out when out is not nil; a non-2xx body is an error
// object that does not fit the success type, so the caller reads it from Body.
func Read(resp *http.Response, err error, out interface{}) (*Response, error) {
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		if isTimeout(err) {
			return nil, fmt.Errorf("%w: %w", ErrTimeout, err)
		}
		return nil, fmt.Errorf("read response: %w", err)
	}

	result := &Response{StatusCode: resp.StatusCode, Body: body}
	if out != nil && len(body) > 0 && result.OK() {
		if err := json.Unmarshal(body, out); err != nil {
			return result, fmt.Errorf("decode response: %w", err)
		}
	}
	return result, nil
}

// buildURL joins the base URL, the path and the non-empty query values.
func (c *Client) buildURL(path string, query map[string]string) (string, error) {
	u, err := url.Parse(c.baseURL + path)
	if err != nil {
		return "", fmt.Errorf("parse url: %w", err)
	}
	if query != nil {
		q := u.Query()
		for k, v := range query {
			if v != "" {
				q.Set(k, v)
			}
		}
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

func (c *Client) setUserAgent(req *http.Request) {
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
}

// setAuth attaches the resolved auth method to the request, as headers only:
// the credential never goes in the URL.
func (c *Client) setAuth(req *http.Request) {
	if c.auth == nil {
		return
	}
	authMethod, value := c.auth.Resolve()
	switch authMethod {
	case "jwt":
		req.Header.Set("Authorization", "Bearer "+value)
	case "api-key":
		req.Header.Set("X-API-Key", value)
	}
}

// Stream opens a long-lived GET (SSE) and returns the response with its body
// unread; the caller closes it. The overall request timeout does not apply
// (it would cut the stream), the connect timeout still does. A non-empty
// lastEventID is sent as the Last-Event-ID header. An expired JWT is
// refreshed first, as for the other requests.
func (c *Client) Stream(ctx context.Context, path string, query map[string]string, lastEventID string) (*http.Response, error) {
	if err := c.refreshIfNeeded(ctx); err != nil {
		return nil, err
	}
	u, err := c.buildURL(path, query)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	c.setUserAgent(req)
	req.Header.Set("Cache-Control", "no-cache")
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	c.setAuth(req)

	resp, err := (&http.Client{Transport: c.http.Transport}).Do(req)
	if err != nil {
		if isTimeout(err) {
			return nil, fmt.Errorf("%w: %w", ErrTimeout, err)
		}
		return nil, fmt.Errorf("request failed: %w", err)
	}
	return resp, nil
}

// LocalError is a failure on the local machine (config or token file write,
// permission, disk). Retrying cannot fix it, unlike a network or server error.
type LocalError struct {
	// Path is the file that could not be written.
	Path string
	Err  error
}

func (e *LocalError) Error() string { return fmt.Sprintf("%s: %v", e.Path, e.Err) }
func (e *LocalError) Unwrap() error { return e.Err }

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// refreshIfNeeded exchanges an expired access token for new ones and persists
// them, within ctx. It only runs on the JWT auth path; API keys are never refreshed.
func (c *Client) refreshIfNeeded(ctx context.Context) error {
	if c.auth == nil || c.tokenStore == nil || !c.auth.NeedsRefresh() {
		return nil
	}
	refreshToken := c.auth.RefreshToken()
	if refreshToken == "" {
		return nil
	}

	var resp apiclient.DtoLoginResponse
	res, err := c.doOnce(ctx, "POST", "/auth/refresh", nil, apiclient.DtoRefreshRequest{RefreshToken: refreshToken}, &resp, false)
	if errors.Is(err, ErrTimeout) {
		// Do not burn a second full timeout on the original request.
		return err
	}
	if err != nil || res.StatusCode != 200 {
		// Refresh failed: send the original request with the existing token so
		// the server surfaces the 401 as it would without auto-refresh.
		return nil
	}

	refreshedToken := ""
	if resp.RefreshToken != nil {
		refreshedToken = *resp.RefreshToken
	}
	refreshed := &Tokens{
		AccessToken:  resp.AccessToken,
		RefreshToken: refreshedToken,
		ExpiresIn:    int64(resp.ExpiresIn),
	}
	// Swap in memory first so the retry uses the fresh access token even if
	// persistence fails below.
	c.auth.UpdateTokens(refreshed)
	if err := c.tokenStore.Save(refreshed); err != nil {
		return &LocalError{Path: c.tokenStore.path, Err: fmt.Errorf("save refreshed tokens: %w", err)}
	}
	return nil
}

// UnmarshalBody is a convenience for parsing response body bytes.
func UnmarshalBody(data []byte, out interface{}) error {
	if len(data) == 0 {
		return fmt.Errorf("empty response body")
	}
	return json.Unmarshal(data, out)
}

// MapExitCode converts an HTTP status code to a CLI exit code.
func MapExitCode(statusCode int) int {
	switch {
	case statusCode >= 200 && statusCode < 300:
		return 0
	case statusCode == 401:
		return 2
	case statusCode == 403:
		return 3
	case statusCode == 404:
		return 4
	case statusCode == 409:
		return 5
	case statusCode == 429:
		return 6
	default:
		return 1
	}
}
