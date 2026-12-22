package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An ostrakon 0.13.0 server answers a reader who only sees a trigger because it is public without
// account_id, owner_id, group_id, public_quota and field_stats.
const (
	publicTriggerJSON = `{"id":"` + testTriggerID + `","name":"status","owner_type":"account","allow_public_events":true,` +
		`"event_mode":"both","tags":[],"visibility":"public","created_at":"2024-01-15T10:30:00Z","updated_at":"2024-01-15T10:30:00Z"}`
	publicMetadataJSON = `{"trigger_id":"` + testTriggerID + `","fields":{"page":"string"},"total_events_analyzed":3}`
)

func runTriggers(t *testing.T, body string, args ...string) string {
	t.Helper()
	resetCommandTree(triggersCmd)
	_, out, err := runAgainstStub(t, authAPIKey, "", replyWith(200, body), append([]string{"triggers"}, args...)...)
	require.NoError(t, err)
	return out
}

func TestTriggersGetPublicOnlyAnswer(t *testing.T) {
	out := runTriggers(t, publicTriggerJSON, "get", testTriggerID, "-o", "json")
	assert.Contains(t, out, `"name": "status"`)
	for _, key := range []string{"account_id", "owner_id", "group_id", "public_quota", "00000000-"} {
		assert.NotContains(t, out, key)
	}

	out = runTriggers(t, publicTriggerJSON, "get", testTriggerID, "-o", "table")
	assert.Contains(t, out, "Name:        status")
	for _, s := range []string{"Group:", "00000000-", "<nil>"} {
		assert.NotContains(t, out, s)
	}
}

func TestTriggersMetadataWithoutFieldStats(t *testing.T) {
	out := runTriggers(t, publicMetadataJSON, "metadata", testTriggerID, "-o", "json")
	assert.Contains(t, out, `"page": "string"`)
	assert.NotContains(t, out, "field_stats")

	for _, format := range []string{"table", "csv"} {
		out = runTriggers(t, publicMetadataJSON, "metadata", testTriggerID, "-o", format)
		assert.Contains(t, out, "page", format)
	}
}

// The full answer of one's own trigger, and of an older server, is printed as before: the keys and
// their order are part of the contract.
func TestTriggersFullAnswerUnchanged(t *testing.T) {
	full := `{"id":"` + testTriggerID + `","account_id":"` + testMemberID + `","owner_id":"` + testMemberID + `",` +
		`"group_id":"` + testTenantID + `","name":"status","owner_type":"account","allow_public_events":true,` +
		`"public_quota":{"current_daily":5,"current_hourly":1,"daily_limit":1000,"hourly_limit":100},"event_mode":"both","tags":[],"visibility":"public",` +
		`"created_at":"2024-01-15T10:30:00Z","updated_at":"2024-01-15T10:30:00Z"}`
	assert.Equal(t, `{
  "account_id": "`+testMemberID+`",
  "allow_public_events": true,
  "created_at": "2024-01-15T10:30:00Z",
  "event_mode": "both",
  "group_id": "`+testTenantID+`",
  "id": "`+testTriggerID+`",
  "name": "status",
  "owner_id": "`+testMemberID+`",
  "owner_type": "account",
  "public_quota": {
    "current_daily": 5,
    "current_hourly": 1,
    "daily_limit": 1000,
    "hourly_limit": 100
  },
  "tags": [],
  "updated_at": "2024-01-15T10:30:00Z",
  "visibility": "public"
}
`, runTriggers(t, full, "get", testTriggerID, "-o", "json", "-q"))

	metadata := `{"trigger_id":"` + testTriggerID + `","fields":{"page":"string"},` +
		`"field_stats":{"page":{"present":3,"distinct":2,"distinct_capped":false}},"total_events_analyzed":3}`
	assert.Equal(t, `{
  "field_stats": {
    "page": {
      "distinct": 2,
      "distinct_capped": false,
      "present": 3
    }
  },
  "fields": {
    "page": "string"
  },
  "total_events_analyzed": 3,
  "trigger_id": "`+testTriggerID+`"
}
`, runTriggers(t, metadata, "metadata", testTriggerID, "-o", "json", "-q"))
}
