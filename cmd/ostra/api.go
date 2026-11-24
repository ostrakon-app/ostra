package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/apiclient"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/client"
)

// api is the generated client (internal/cli/apiclient). It sends through
// apiClient, which owns auth, token refresh and timeouts.
var api *apiclient.Client

// bg is the context of one-shot API calls: the command ends with the request.
var bg = context.Background()

// respond returns a function that drains the result of a generated client call
// into a client.Response, decoding a 2xx body into out:
//
//	httpResp, err := respond(&resp)(api.GetTriggers(bg, nil))
func respond(out interface{}) func(*http.Response, error) (*client.Response, error) {
	return func(resp *http.Response, err error) (*client.Response, error) {
		return client.Read(resp, err, out)
	}
}

// optStr returns nil for an empty string, so an unset flag is left out of the
// query instead of being sent empty.
func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// deref returns the value of an optional field, empty when unset.
func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// jsonReader encodes a PATCH body built as a patchBody (nil values mean null).
// The values are strings, nil and API structs: Marshal cannot fail on them.
func jsonReader(v interface{}) io.Reader {
	data, _ := json.Marshal(v)
	return bytes.NewReader(data)
}
