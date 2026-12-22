package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testPaneID    = "55555555-5555-5555-5555-555555555555"
	testTriggerID = "66666666-6666-6666-6666-666666666666"
)

const paneJSON = `{"id":"` + testPaneID + `","account_id":"` + testMemberID + `","scope_type":"trigger","scope_id":"` + testTriggerID + `","name":"Hourly","config":{"viz":"heatmap","dimension":"metadata.hour","cross":"metadata.weekday","interval":"1h"},"position":0,"width":"half","created_at":"2024-01-15T10:30:00Z","updated_at":"2024-01-15T10:30:00Z"}`

func TestPanes_APIKeyFailsLocally(t *testing.T) {
	commands := [][]string{
		{"panes", "list"},
		{"panes", "list", "--trigger", testTriggerID},
		{"panes", "list", "--group", testTriggerID},
		{"panes", "create", "--trigger", testTriggerID, "--name", "n", "--viz", "bars", "--dimension", "d", "--interval", "1h"},
		{"panes", "update", testPaneID, "--name", "n"},
		{"panes", "delete", testPaneID},
	}
	for _, args := range commands {
		t.Run(args[1], func(t *testing.T) {
			reqs, _, err := runAgainstStub(t, authAPIKey, "", replyWith(200, `[]`), args...)
			var ee *exitError
			require.ErrorAs(t, err, &ee)
			assert.Equal(t, 3, ee.code)
			assert.Equal(t, "forbidden", ee.errCode)
			assert.Equal(t, "panes require a login session (ostra auth login), API keys are not accepted", ee.message)
			assert.Empty(t, reqs, "no request must be sent")
		})
	}
}

func TestPanesList(t *testing.T) {
	list := `[` + paneJSON + `]`

	t.Run("all with count", func(t *testing.T) {
		reqs, out, err := runAgainstStub(t, authJWT, "", replyWith(200, list), "panes", "list", "-o", "table")
		require.NoError(t, err)
		require.Len(t, reqs, 1)
		assert.Equal(t, "/panes", reqs[0].Path)
		assert.Contains(t, out, testPaneID)
		assert.Contains(t, out, "Hourly")
		assert.Contains(t, out, "1 pane(s)")
	})

	t.Run("by trigger", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(200, list), "panes", "list", "--trigger", testTriggerID, "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, "/triggers/"+testTriggerID+"/panes", reqs[0].Path)
	})

	t.Run("by group", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(200, list), "panes", "list", "--group", testTriggerID, "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, "/groups/"+testTriggerID+"/panes", reqs[0].Path)
	})

	t.Run("trigger and group are exclusive", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(200, list), "panes", "list", "--trigger", "a", "--group", "b")
		require.Error(t, err)
		assert.Empty(t, reqs)
	})

	t.Run("json", func(t *testing.T) {
		_, out, err := runAgainstStub(t, authJWT, "", replyWith(200, `[]`), "panes", "list", "-o", "json")
		require.NoError(t, err)
		assert.JSONEq(t, `{"data":[]}`, out)
	})

	t.Run("csv has no count line", func(t *testing.T) {
		_, out, err := runAgainstStub(t, authJWT, "", replyWith(200, list), "panes", "list", "-o", "csv")
		require.NoError(t, err)
		assert.NotContains(t, out, "pane(s)")
		assert.Contains(t, out, "ID,Name,Scope")
	})
}

func TestPanesShowPublic(t *testing.T) {
	pub := strings.Replace(paneJSON, `"position":0`, `"position":0,"public":true`, 1)
	list := `[` + pub + `]`

	t.Run("list table column", func(t *testing.T) {
		_, out, err := runAgainstStub(t, authJWT, "", replyWith(200, list), "panes", "list", "-o", "table")
		require.NoError(t, err)
		assert.Contains(t, out, "PUBLIC")
		assert.Contains(t, out, "true")
	})

	t.Run("list csv column", func(t *testing.T) {
		_, out, err := runAgainstStub(t, authJWT, "", replyWith(200, `[`+paneJSON+`]`), "panes", "list", "-o", "csv")
		require.NoError(t, err)
		assert.Contains(t, out, "Position,Public")
		assert.Contains(t, out, ",false")
	})

	t.Run("list json", func(t *testing.T) {
		_, out, err := runAgainstStub(t, authJWT, "", replyWith(200, list), "panes", "list", "-o", "json")
		require.NoError(t, err)
		assert.Contains(t, out, `"public": true`)
	})

	t.Run("update json", func(t *testing.T) {
		_, out, err := runAgainstStub(t, authJWT, "", replyWith(200, pub), "panes", "update", testPaneID, "--public", "-o", "json")
		require.NoError(t, err)
		assert.Contains(t, out, `"public": true`)
	})
}

func TestPanesCreate(t *testing.T) {
	t.Run("on a trigger", func(t *testing.T) {
		reqs, out, err := runAgainstStub(t, authJWT, "", replyWith(201, paneJSON),
			"panes", "create", "--trigger", testTriggerID, "--name", "Hourly", "--viz", "heatmap",
			"--dimension", "metadata.hour", "--cross", "metadata.weekday", "--interval", "1h", "--range", "7d",
			"--filters", `{"env":"prod"}`, "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, "POST", reqs[0].Method)
		assert.Equal(t, "/panes", reqs[0].Path)
		assert.JSONEq(t, `{"scope_type":"trigger","scope_id":"`+testTriggerID+`","name":"Hourly","config":{"viz":"heatmap","dimension":"metadata.hour","cross":"metadata.weekday","filters":{"env":"prod"},"range":"7d","interval":"1h"}}`, reqs[0].Body)
		assert.Contains(t, out, "Created pane Hourly ("+testPaneID+")")
	})

	t.Run("on a group", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(201, paneJSON),
			"panes", "create", "--group", testTriggerID, "--name", "n", "--viz", "bars", "--dimension", "d", "--interval", "1d")
		require.NoError(t, err)
		assert.Contains(t, reqs[0].Body, `"scope_type":"group"`)
	})

	t.Run("exactly one scope", func(t *testing.T) {
		for _, scope := range [][]string{{}, {"--trigger", testTriggerID, "--group", testTriggerID}} {
			args := append([]string{"panes", "create", "--name", "n", "--viz", "bars", "--dimension", "d", "--interval", "1d"}, scope...)
			reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(201, paneJSON), args...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "exactly one of --trigger or --group")
			assert.Empty(t, reqs)
		}
	})

	t.Run("invalid scope id", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(201, paneJSON),
			"panes", "create", "--trigger", "nope", "--name", "n", "--viz", "bars", "--dimension", "d", "--interval", "1d")
		require.Error(t, err)
		assert.Empty(t, reqs)
	})

	t.Run("filters must be an object", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(201, paneJSON),
			"panes", "create", "--trigger", testTriggerID, "--name", "n", "--viz", "bars", "--dimension", "d", "--interval", "1d", "--filters", "[1]")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--filters must be a JSON object")
		assert.Empty(t, reqs)
	})

	t.Run("required flags", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(201, paneJSON), "panes", "create", "--trigger", testTriggerID, "--name", "n")
		require.Error(t, err)
		assert.Empty(t, reqs)
	})
}

func TestPanesUpdate(t *testing.T) {
	t.Run("name and width only: no config read", func(t *testing.T) {
		reqs, out, err := runAgainstStub(t, authJWT, "", replyWith(200, paneJSON), "panes", "update", testPaneID, "--name", "New", "--width", "full", "-o", "table")
		require.NoError(t, err)
		require.Len(t, reqs, 1)
		assert.Equal(t, "PATCH", reqs[0].Method)
		assert.Equal(t, "/panes/"+testPaneID, reqs[0].Path)
		assert.JSONEq(t, `{"name":"New","width":"full"}`, reqs[0].Body)
		assert.Contains(t, out, "Updated pane "+testPaneID)
	})

	t.Run("config flag merges into the current config", func(t *testing.T) {
		full := strings.Replace(paneJSON, `"interval":"1h"}`, `"interval":"1h","range":"7d","filters":{"env":"prod","tier":1}}`, 1)
		reply := func(r *http.Request) (int, string) {
			if r.Method == "GET" {
				return 200, `[` + full + `]`
			}
			return 200, full
		}

		reqs, _, err := runAgainstStub(t, authJWT, "", reply, "panes", "update", testPaneID, "--interval", "6h", "--cross", "", "-o", "table")
		require.NoError(t, err)
		require.Len(t, reqs, 2)
		assert.Equal(t, "/panes", reqs[0].Path)
		assert.JSONEq(t, `{"config":{"viz":"heatmap","dimension":"metadata.hour","interval":"6h","range":"7d","filters":{"env":"prod","tier":1}}}`, reqs[1].Body)

		reqs, _, err = runAgainstStub(t, authJWT, "", reply, "panes", "update", testPaneID, "--filters", `{"region":"eu"}`, "-o", "table")
		require.NoError(t, err)
		require.Len(t, reqs, 2)
		assert.JSONEq(t, `{"config":{"viz":"heatmap","dimension":"metadata.hour","cross":"metadata.weekday","interval":"1h","range":"7d","filters":{"region":"eu"}}}`, reqs[1].Body)

		reqs, _, err = runAgainstStub(t, authJWT, "", reply, "panes", "update", testPaneID, "--range", "", "-o", "table")
		require.NoError(t, err)
		require.Len(t, reqs, 2)
		assert.JSONEq(t, `{"config":{"viz":"heatmap","dimension":"metadata.hour","cross":"metadata.weekday","interval":"1h","filters":{"env":"prod","tier":1}}}`, reqs[1].Body)
	})

	t.Run("uppercase pane id is accepted", func(t *testing.T) {
		// testPaneID is all digits, so use an id where case matters.
		const lowerID = "abcdefab-5555-5555-5555-555555555555"
		upper := strings.ToUpper(lowerID)
		pane := strings.Replace(paneJSON, testPaneID, lowerID, 1)
		reply := func(r *http.Request) (int, string) {
			if r.Method == "GET" {
				return 200, `[` + pane + `]`
			}
			return 200, pane
		}
		reqs, _, err := runAgainstStub(t, authJWT, "", reply, "panes", "update", upper, "--interval", "6h", "-o", "table")
		require.NoError(t, err)
		require.Len(t, reqs, 2)
		assert.Equal(t, "PATCH", reqs[1].Method)
	})

	t.Run("unknown pane", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(200, `[]`), "panes", "update", testPaneID, "--viz", "bars")
		var ee *exitError
		require.ErrorAs(t, err, &ee)
		assert.Equal(t, 4, ee.code)
		assert.Len(t, reqs, 1)
	})

	t.Run("public flag absent sends no public", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(200, paneJSON), "panes", "update", testPaneID, "--name", "New", "-o", "table")
		require.NoError(t, err)
		require.Len(t, reqs, 1)
		assert.NotContains(t, reqs[0].Body, "public")
	})

	t.Run("public flag alone sends true", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(200, paneJSON), "panes", "update", testPaneID, "--public", "-o", "table")
		require.NoError(t, err)
		require.Len(t, reqs, 1)
		assert.JSONEq(t, `{"public":true}`, reqs[0].Body)
	})

	t.Run("public=true sends true", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(200, paneJSON), "panes", "update", testPaneID, "--public=true", "-o", "table")
		require.NoError(t, err)
		assert.JSONEq(t, `{"public":true}`, reqs[0].Body)
	})

	t.Run("public=false sends false", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(200, paneJSON), "panes", "update", testPaneID, "--public=false", "-o", "table")
		require.NoError(t, err)
		require.Len(t, reqs, 1)
		assert.JSONEq(t, `{"public":false}`, reqs[0].Body)
	})

	t.Run("public with name", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(200, paneJSON), "panes", "update", testPaneID, "--name", "N", "--public", "-o", "table")
		require.NoError(t, err)
		assert.JSONEq(t, `{"name":"N","public":true}`, reqs[0].Body)
	})

	t.Run("public 403 is exit 3 with a manage hint", func(t *testing.T) {
		reply := replyWith(403, `{"error":"forbidden","message":"no access to this scope"}`)
		_, _, err := runAgainstStub(t, authJWT, "", reply, "panes", "update", testPaneID, "--public")
		var ee *exitError
		require.ErrorAs(t, err, &ee)
		assert.Equal(t, 3, ee.code)
		assert.Contains(t, ee.message, "manage right on its trigger")
	})

	t.Run("public 400 keeps the server reason", func(t *testing.T) {
		for _, msg := range []string{
			"a public pane cannot use a server-generated key",
			"only a pane of a trigger can be public",
		} {
			reply := replyWith(400, `{"error":"invalid_request","message":"`+msg+`"}`)
			_, _, err := runAgainstStub(t, authJWT, "", reply, "panes", "update", testPaneID, "--public")
			var ee *exitError
			require.ErrorAs(t, err, &ee)
			assert.Equal(t, 1, ee.code)
			assert.Contains(t, ee.message, msg)
		}
	})

	t.Run("403 without public gets the hint", func(t *testing.T) {
		reply := replyWith(403, `{"error":"forbidden","message":"no access to this scope"}`)
		_, _, err := runAgainstStub(t, authJWT, "", reply, "panes", "update", testPaneID, "--name", "x")
		var ee *exitError
		require.ErrorAs(t, err, &ee)
		assert.Equal(t, 3, ee.code)
		assert.Contains(t, ee.message, "no access to this scope")
		assert.Contains(t, ee.message, "public")
		assert.Contains(t, ee.message, "manage right on its trigger")
		assert.Contains(t, ee.message, "--public=false")
	})

	t.Run("needs a flag", func(t *testing.T) {
		reqs, _, err := runAgainstStub(t, authJWT, "", replyWith(200, paneJSON), "panes", "update", testPaneID)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no fields to update")
		assert.Empty(t, reqs)
	})
}

func TestPanesDelete(t *testing.T) {
	reqs, out, err := runAgainstStub(t, authJWT, "", replyWith(204, ``), "panes", "delete", testPaneID)
	require.NoError(t, err)
	assert.Equal(t, "DELETE", reqs[0].Method)
	assert.Equal(t, "/panes/"+testPaneID, reqs[0].Path)
	assert.Contains(t, out, "Deleted pane "+testPaneID)
}

func TestPanes_APIErrorIsReadable(t *testing.T) {
	reply := replyWith(404, `{"error":"not_found","message":"trigger not found"}`)
	_, _, err := runAgainstStub(t, authJWT, "", reply, "panes", "list", "--trigger", testTriggerID)
	var ee *exitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, 4, ee.code)
	assert.Equal(t, "trigger not found", ee.message)
}
