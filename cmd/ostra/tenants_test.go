package main

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testTenantID = "11111111-1111-1111-1111-111111111111"
	testMemberID = "22222222-2222-2222-2222-222222222222"
	testInvID    = "33333333-3333-3333-3333-333333333333"
)

const tenantJSON = `{"id":"` + testTenantID + `","name":"Acme","slug":"acme","owner_id":"` + testMemberID + `","plan":"free","color":"#6366f1","trigger_count":3,"created_at":"2024-01-15T10:30:00Z","updated_at":"2024-01-15T10:30:00Z"}`
const memberJSON = `{"id":"` + testMemberID + `","tenant_id":"` + testTenantID + `","account_id":"44444444-4444-4444-4444-444444444444","role":"admin","joined_at":"2024-01-15T10:30:00Z","display_name":"Alice"}`

func TestTenantsList(t *testing.T) {
	reqs, out, err := runAgainstStub(t, authAPIKey, "", replyWith(200, `[`+`{"id":"`+testTenantID+`","name":"Acme","slug":"acme","owner_id":"`+testMemberID+`","plan":"free","color":"","trigger_count":3,"created_at":"2024-01-15T10:30:00Z","updated_at":"2024-01-15T10:30:00Z","role":"owner"}]`),
		"tenants", "list", "-o", "table")
	require.NoError(t, err)
	require.Len(t, reqs, 1)
	assert.Equal(t, "GET", reqs[0].Method)
	assert.Equal(t, "/tenants", reqs[0].Path)
	assert.Contains(t, out, testTenantID)
	assert.Contains(t, out, "Acme")
	assert.Contains(t, out, "owner")
}

func TestTenantsList_JSON(t *testing.T) {
	_, out, err := runAgainstStub(t, authAPIKey, "", replyWith(200, `[]`), "tenants", "list", "-o", "json")
	require.NoError(t, err)
	assert.JSONEq(t, `{"data":[]}`, out)
}

func TestTenantsGet(t *testing.T) {
	reqs, out, err := runAgainstStub(t, authAPIKey, "", replyWith(200, tenantJSON[:len(tenantJSON)-1]+`,"role":"owner"}`),
		"tenants", "get", testTenantID, "-o", "table")
	require.NoError(t, err)
	assert.Equal(t, "/tenants/"+testTenantID, reqs[0].Path)
	assert.Contains(t, out, "Slug:        acme")
	assert.Contains(t, out, "Role:        owner")
}

func TestTenantsCreate(t *testing.T) {
	reqs, out, err := runAgainstStub(t, authAPIKey, "", replyWith(201, tenantJSON),
		"tenants", "create", "--name", "Acme", "--slug", "acme", "--description", "d", "--color", "#6366f1", "-o", "table")
	require.NoError(t, err)
	assert.Equal(t, "POST", reqs[0].Method)
	assert.Equal(t, "/tenants", reqs[0].Path)
	assert.JSONEq(t, `{"name":"Acme","slug":"acme","description":"d","color":"#6366f1"}`, reqs[0].Body)
	assert.Contains(t, out, "Created tenant Acme ("+testTenantID+")")
}

func TestTenantsCreate_RequiresName(t *testing.T) {
	reqs, _, err := runAgainstStub(t, authAPIKey, "", replyWith(201, tenantJSON), "tenants", "create")
	require.Error(t, err)
	assert.Empty(t, reqs)
}

func TestTenantsUpdate(t *testing.T) {
	t.Run("sends only the passed fields", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authAPIKey, "", replyWith(200, tenantJSON),
			"tenants", "update", testTenantID, "--name", "New", "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, "PATCH", reqs[0].Method)
		assert.Equal(t, "/tenants/"+testTenantID, reqs[0].Path)
		assert.JSONEq(t, `{"name":"New"}`, reqs[0].Body)
	})

	t.Run("empty description and color clear with an empty string", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authAPIKey, "", replyWith(200, tenantJSON),
			"tenants", "update", testTenantID, "--description", "", "--color", "", "-o", "table")
		require.NoError(t, err)
		assert.JSONEq(t, `{"description":"","color":""}`, reqs[0].Body)
	})

	t.Run("empty name is rejected locally", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authAPIKey, "", replyWith(200, tenantJSON),
			"tenants", "update", testTenantID, "--name", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "a name cannot be cleared")
		assert.Empty(t, reqs)
	})

	t.Run("needs a flag", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authAPIKey, "", replyWith(200, tenantJSON), "tenants", "update", testTenantID)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no fields to update")
		assert.Empty(t, reqs)
	})
}

func TestTenantsDelete(t *testing.T) {
	t.Run("--yes skips the prompt", func(t *testing.T) {
		reqs, out, err := runAgainstStub(t, authAPIKey, "", replyWith(204, ``), "tenants", "delete", testTenantID, "--yes")
		require.NoError(t, err)
		require.Len(t, reqs, 1)
		assert.Equal(t, "DELETE", reqs[0].Method)
		assert.Equal(t, "/tenants/"+testTenantID, reqs[0].Path)
		assert.JSONEq(t, `{"transfer_triggers":false}`, reqs[0].Body)
		assert.NotContains(t, out, "[y/N]")
		assert.Contains(t, out, "Deleted tenant "+testTenantID)
	})

	t.Run("prompt accepted", func(t *testing.T) {
		reqs, out, err := runAgainstStub(t, authAPIKey, "y\n", replyWith(204, ``), "tenants", "delete", testTenantID)
		require.NoError(t, err)
		require.Len(t, reqs, 1)
		assert.Contains(t, out, "[y/N]")
	})

	for name, answer := range map[string]string{"prompt refused": "n\n", "prompt unanswered": ""} {
		t.Run(name, func(t *testing.T) {
			reqs, out, err := runAgainstStub(t, authAPIKey, answer, replyWith(204, ``), "tenants", "delete", testTenantID)
			require.NoError(t, err)
			assert.Empty(t, reqs, "no request without confirmation")
			assert.Contains(t, out, "Cancelled.")
		})
	}

	t.Run("--transfer-triggers is sent", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authAPIKey, "", replyWith(204, ``), "tenants", "delete", testTenantID, "-y", "--transfer-triggers")
		require.NoError(t, err)
		assert.JSONEq(t, `{"transfer_triggers":true}`, reqs[0].Body)
	})
}

func TestTenantsMembers(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		reqs, out, err := runAgainstStub(t, authAPIKey, "", replyWith(200, `[`+memberJSON+`]`), "tenants", "members", "list", testTenantID, "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, "/tenants/"+testTenantID+"/members", reqs[0].Path)
		assert.Contains(t, out, testMemberID)
		assert.Contains(t, out, "Alice")
	})

	t.Run("set-role", func(t *testing.T) {
		reqs, out, err := runAgainstStub(t, authAPIKey, "", replyWith(200, memberJSON), "tenants", "members", "set-role", testTenantID, testMemberID, "admin", "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, "PATCH", reqs[0].Method)
		assert.Equal(t, "/tenants/"+testTenantID+"/members/"+testMemberID, reqs[0].Path)
		assert.JSONEq(t, `{"role":"admin"}`, reqs[0].Body)
		assert.Contains(t, out, "is now admin")
	})

	t.Run("remove", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authAPIKey, "", replyWith(200, `{"success":true}`), "tenants", "members", "remove", testTenantID, testMemberID)
		require.NoError(t, err)
		assert.Equal(t, "DELETE", reqs[0].Method)
		assert.Equal(t, "/tenants/"+testTenantID+"/members/"+testMemberID, reqs[0].Path)
	})

	t.Run("leave", func(t *testing.T) {
		reqs, out, err := runAgainstStub(t, authAPIKey, "", replyWith(200, `{"success":true}`), "tenants", "leave", testTenantID, "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, "POST", reqs[0].Method)
		assert.Equal(t, "/tenants/"+testTenantID+"/leave", reqs[0].Path)
		assert.Contains(t, out, "Left tenant")
	})
}

func TestTenantsInvitations(t *testing.T) {
	const invJSON = `{"id":"` + testInvID + `","tenant_id":"` + testTenantID + `","token":"tok123","role":"member","created_by":"` + testMemberID + `","expires_at":"2099-01-22T10:30:00Z","created_at":"2024-01-15T10:30:00Z"}`

	t.Run("list", func(t *testing.T) {
		list := `[{"id":"` + testInvID + `","tenant_id":"` + testTenantID + `","token_preview":"tok1...","role":"member","created_by":"` + testMemberID + `","expires_at":"2099-01-22T10:30:00Z","created_at":"2024-01-15T10:30:00Z"}]`
		reqs, out, err := runAgainstStub(t, authAPIKey, "", replyWith(200, list), "tenants", "invitations", "list", testTenantID, "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, "/tenants/"+testTenantID+"/invitations", reqs[0].Path)
		assert.Contains(t, out, "tok1...")
		assert.Contains(t, out, "pending")
	})

	t.Run("create prints token and link", func(t *testing.T) {
		reqs, out, err := runAgainstStub(t, authAPIKey, "", replyWith(201, invJSON),
			"tenants", "invitations", "create", testTenantID, "--role", "viewer", "--expires-in", "24", "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, "POST", reqs[0].Method)
		assert.JSONEq(t, `{"role":"viewer","expires_in":24}`, reqs[0].Body)
		assert.Contains(t, out, "Token:   tok123")
		assert.Contains(t, out, "/#/invitations/tok123")
	})

	t.Run("create quiet prints the token only", func(t *testing.T) {
		_, out, err := runAgainstStub(t, authAPIKey, "", replyWith(201, invJSON), "tenants", "invitations", "create", testTenantID, "-q")
		require.NoError(t, err)
		assert.Equal(t, "tok123\n", out)
	})

	t.Run("revoke", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authAPIKey, "", replyWith(204, ``), "tenants", "invitations", "revoke", testTenantID, testInvID)
		require.NoError(t, err)
		assert.Equal(t, "DELETE", reqs[0].Method)
		assert.Equal(t, "/tenants/"+testTenantID+"/invitations/"+testInvID, reqs[0].Path)
	})

	t.Run("show", func(t *testing.T) {
		preview := `{"tenant_id":"` + testTenantID + `","tenant_name":"Acme","tenant_slug":"acme","role":"member","expires_at":"2099-01-22T10:30:00Z","inviter_display_name":"Alice"}`
		reqs, out, err := runAgainstStub(t, authAPIKey, "", replyWith(200, preview), "tenants", "invitations", "show", "tok123", "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, "GET", reqs[0].Method)
		assert.Equal(t, "/tenants/invitations/tok123", reqs[0].Path)
		assert.Contains(t, out, "Acme (acme)")
		assert.Contains(t, out, "Invited by: Alice")
	})

	t.Run("accept", func(t *testing.T) {
		reqs, out, err := runAgainstStub(t, authAPIKey, "", replyWith(200, memberJSON), "tenants", "invitations", "accept", "tok123", "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, "POST", reqs[0].Method)
		assert.Equal(t, "/tenants/invitations/tok123/accept", reqs[0].Path)
		assert.Contains(t, out, "Joined tenant "+testTenantID+" as admin")
	})
}

func TestTenants_ForbiddenIsReadable(t *testing.T) {
	reply := func(*http.Request) (int, string) {
		return 403, `{"error":"forbidden","message":"insufficient permissions"}`
	}
	cases := []struct {
		name string
		args []string
	}{
		{"tenants list", []string{"tenants", "list"}},
		{"tenants get", []string{"tenants", "get", testTenantID}},
		{"tenants create", []string{"tenants", "create", "--name", "Acme"}},
		{"tenants update", []string{"tenants", "update", testTenantID, "--name", "Acme"}},
		{"tenants delete", []string{"tenants", "delete", testTenantID, "--yes"}},
		{"tenants leave", []string{"tenants", "leave", testTenantID}},
		{"members list", []string{"tenants", "members", "list", testTenantID}},
		{"members set-role", []string{"tenants", "members", "set-role", testTenantID, testMemberID, "viewer"}},
		{"members remove", []string{"tenants", "members", "remove", testTenantID, testMemberID}},
		{"invitations list", []string{"tenants", "invitations", "list", testTenantID}},
		{"invitations create", []string{"tenants", "invitations", "create", testTenantID}},
		{"invitations revoke", []string{"tenants", "invitations", "revoke", testTenantID, testMemberID}},
		{"invitations show", []string{"tenants", "invitations", "show", "tok"}},
		{"invitations accept", []string{"tenants", "invitations", "accept", "tok"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runAgainstStub(t, authAPIKey, "", reply, tc.args...)
			var ee *exitError
			require.ErrorAs(t, err, &ee)
			assert.Equal(t, 3, ee.code)
			assert.Equal(t, "forbidden", ee.errCode)
			assert.Equal(t, "insufficient permissions", ee.message)
		})
	}
}

func TestTenantsGet_HidesEmptyDescription(t *testing.T) {
	for name, desc := range map[string]string{"absent": "", "empty": `,"description":""`, "set": `,"description":"Our team"`} {
		t.Run(name, func(t *testing.T) {
			body := tenantJSON[:len(tenantJSON)-1] + desc + `}`
			_, out, err := runAgainstStub(t, authAPIKey, "", replyWith(200, body), "tenants", "get", testTenantID, "-o", "table")
			require.NoError(t, err)
			if name == "set" {
				assert.Contains(t, out, "Description: Our team")
			} else {
				assert.NotContains(t, out, "Description:")
			}
		})
	}
}
