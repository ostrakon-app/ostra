package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// BEC-272: an icon is required, so `groups update --icon ""` must fail before
// any request instead of sending the null the server rejects with a 400.
func TestGroupsUpdate_IconCannotBeCleared(t *testing.T) {
	const groupID = "6f9619ff-8b86-d011-b42d-00c04fc964ff"

	run := func(t *testing.T, args ...string) (bodies []string, err error) {
		t.Helper()
		resetSendState(t)
		resetFlagSet(groupsUpdateCmd)

		var mu sync.Mutex
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			bodies = append(bodies, string(b))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"` + groupID + `","name":"g","color":"#fff","icon":"folder"}`))
		}))
		t.Cleanup(srv.Close)
		t.Setenv("OSTRA_ENDPOINT", srv.URL)
		t.Setenv("OSTRA_API_KEY", "sk_test")

		rootCmd.SetArgs(append([]string{"groups", "update", groupID}, args...))
		captureStdout(t, func() { err = rootCmd.Execute() })
		return bodies, err
	}

	for _, icon := range []string{"", "  "} {
		t.Run("empty icon "+icon, func(t *testing.T) {
			bodies, err := run(t, "--icon", icon)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "an icon cannot be cleared: pass an icon name")
			assert.Empty(t, bodies, "no request must be sent")
		})
	}

	t.Run("icon name still sent", func(t *testing.T) {
		bodies, err := run(t, "--icon", "folder")
		require.NoError(t, err)
		require.Len(t, bodies, 1)
		assert.JSONEq(t, `{"icon":"folder"}`, bodies[0])
	})
}
