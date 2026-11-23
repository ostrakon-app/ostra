package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// BEC-310: `<tenants|groups|triggers> create` takes the name as a positional
// argument, and --name keeps working.
func TestCreateNameArg(t *testing.T) {
	const groupJSON = `{"id":"6f9619ff-8b86-d011-b42d-00c04fc964ff","name":"Acme","color":"#fff","icon":"folder"}`
	const triggerJSON = `{"id":"6f9619ff-8b86-d011-b42d-00c04fc964ff","name":"Acme"}`

	cmds := []struct {
		resource string
		path     string
		reply    string
		extra    []string
	}{
		{"tenants", "/tenants", tenantJSON, nil},
		{"groups", "/groups", groupJSON, []string{"--color", "#fff", "--icon", "folder"}},
		{"triggers", "/triggers", triggerJSON, nil},
	}

	for _, c := range cmds {
		t.Run(c.resource, func(t *testing.T) {
			run := func(t *testing.T, args ...string) ([]recordedRequest, error) {
				t.Helper()
				resetCommandTree(groupsCmd)
				resetCommandTree(triggersCmd)
				reqs, _, err := runAgainstStub(t, authAPIKey, "", replyWith(201, c.reply),
					append(append([]string{c.resource, "create"}, args...), c.extra...)...)
				return reqs, err
			}

			t.Run("positional only", func(t *testing.T) {
				reqs, err := run(t, "Acme")
				require.NoError(t, err)
				require.Len(t, reqs, 1)
				assert.Equal(t, c.path, reqs[0].Path)
				assert.Contains(t, reqs[0].Body, `"name":"Acme"`)
			})
			t.Run("flag only", func(t *testing.T) {
				reqs, err := run(t, "--name", "Acme")
				require.NoError(t, err)
				require.Len(t, reqs, 1)
				assert.Contains(t, reqs[0].Body, `"name":"Acme"`)
			})
			t.Run("both equal", func(t *testing.T) {
				reqs, err := run(t, "Acme", "--name", "Acme")
				require.NoError(t, err)
				require.Len(t, reqs, 1)
				assert.Contains(t, reqs[0].Body, `"name":"Acme"`)
			})
			t.Run("both different", func(t *testing.T) {
				reqs, err := run(t, "Acme", "--name", "Other")
				require.Error(t, err)
				assert.Contains(t, err.Error(), `the name is given twice with different values ("Acme" and --name "Other")`)
				assert.Empty(t, reqs)
			})
			t.Run("neither keeps the required error", func(t *testing.T) {
				reqs, err := run(t)
				require.Error(t, err)
				assert.EqualError(t, err, `required flag(s) "name" not set`)
				assert.Empty(t, reqs)
			})
			t.Run("two positionals rejected", func(t *testing.T) {
				reqs, err := run(t, "a", "b")
				require.Error(t, err)
				assert.Empty(t, reqs)
			})
		})
	}
}
