package main

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// BEC-312: `events stats --measure sum:<key>` sends the measure to the API and
// shows the sum next to the count.
func TestEventsStatsMeasure(t *testing.T) {
	const id = "6f9619ff-8b86-d011-b42d-00c04fc964ff"
	const sumReply = `{"trigger_id":"` + id + `","from":"a","to":"b","total":3,"measure":"sum:cost_usd","total_value":1.75,` +
		`"buckets":[{"time":"2026-01-01T00:00:00Z","count":2,"value":1.25},{"time":"2026-01-02T00:00:00Z","count":1,"value":0.5}]}`
	const countReply = `{"trigger_id":"` + id + `","from":"a","to":"b","total":3,"buckets":[{"time":"2026-01-01T00:00:00Z","count":3}]}`

	run := func(t *testing.T, reply string, status int, args ...string) ([]recordedRequest, string, error) {
		t.Helper()
		resetCommandTree(eventsCmd)
		return runAgainstStub(t, authAPIKey, "", replyWith(status, reply), append([]string{"events", "stats", id}, args...)...)
	}

	t.Run("sum is sent as measure=sum:key", func(t *testing.T) {
		reqs, out, err := run(t, sumReply, 200, "--measure", "sum:cost_usd", "-o", "table")
		require.NoError(t, err)
		require.Len(t, reqs, 1)
		assert.Equal(t, "/triggers/"+id+"/stats", reqs[0].Path)
		q, perr := url.ParseQuery(reqs[0].Query)
		require.NoError(t, perr)
		assert.Equal(t, "sum:cost_usd", q.Get("measure"))
		assert.Contains(t, out, "Sum:     1.75")
		assert.Contains(t, out, "VALUE")
		assert.Contains(t, out, "1.25")
	})

	t.Run("default sends no measure and keeps the count output", func(t *testing.T) {
		reqs, out, err := run(t, countReply, 200, "-o", "table")
		require.NoError(t, err)
		require.Len(t, reqs, 1)
		q, perr := url.ParseQuery(reqs[0].Query)
		require.NoError(t, perr)
		assert.False(t, q.Has("measure"))
		assert.Contains(t, out, "Total:   3")
		assert.NotContains(t, out, "VALUE")
	})

	t.Run("csv adds the Value column", func(t *testing.T) {
		_, out, err := run(t, sumReply, 200, "--measure", "sum:cost_usd", "-o", "csv")
		require.NoError(t, err)
		assert.Contains(t, out, "Time,Count,Value")
		assert.Contains(t, out, "2026-01-01T00:00:00Z,2,1.25")
	})

	t.Run("a 400 is readable", func(t *testing.T) {
		_, _, err := run(t, `{"error":"invalid_request","message":"invalid measure, expected count or sum:<metadata key>"}`, 400, "--measure", "avg:x")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid measure, expected count or sum:<metadata key>")
	})
}
