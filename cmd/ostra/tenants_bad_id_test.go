package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTenantsGet_InvalidIDIsReadable checks that the 400 the API returns for a
// malformed tenant id (code and message) surfaces as a readable error.
func TestTenantsGet_InvalidIDIsReadable(t *testing.T) {
	reply := replyWith(400, `{"error":"invalid tenant_id format","message":"tenant id must be a valid UUID"}`)
	_, _, err := runAgainstStub(t, authAPIKey, "", reply, "tenants", "get", "not-a-uuid")
	var ee *exitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, "invalid tenant_id format", ee.errCode)
	assert.Equal(t, "tenant id must be a valid UUID", ee.message)
	assert.NotEmpty(t, ee.Error())
}
