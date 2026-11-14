package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// Client is the bctl HTTP client.
type Client struct {
	baseURL string
	auth    *AuthResolver
	http    *http.Client
}

// New creates a new bctl client.
func New(baseURL string, auth *AuthResolver) *Client {
	return &Client{
		baseURL: baseURL,
		auth:    auth,
		http:    &http.Client{},
	}
}

// Response wraps an HTTP response with status code.
type Response struct {
	StatusCode int
	Body       []byte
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
	u, err := url.Parse(c.baseURL + path)
	if err != nil {
		return nil, fmt.Errorf("parse url: %w", err)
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

	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal body: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequest(method, u.String(), bodyReader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")

	if c.auth != nil {
		authMethod, value := c.auth.Resolve()
		switch authMethod {
		case "jwt":
			req.Header.Set("Authorization", "Bearer "+value)
		case "api-key":
			req.Header.Set("X-API-Key", value)
		}
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	result := &Response{
		StatusCode: resp.StatusCode,
		Body:       respBody,
	}

	if out != nil && len(respBody) > 0 {
		if err := json.Unmarshal(respBody, out); err != nil {
			return result, fmt.Errorf("decode response: %w", err)
		}
	}

	return result, nil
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
