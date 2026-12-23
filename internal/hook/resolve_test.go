package hook

import (
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func theStore(h *harness) store { return newStore("codex", h.api.URL+"/api/v1") }

// unthrottle lets the next event resolve again at once.
func unthrottle(t *testing.T, st store) {
	old := time.Now().Add(-2 * resolveThrottle)
	require.NoError(t, os.Chtimes(st.stampFile(), old, old))
}

func expire(t *testing.T, st store) {
	c := st.read()
	c.FetchedAt = time.Now().Add(-2 * cacheTTL).Unix()
	require.NoError(t, writeJSON(st.cacheFile(), c))
}

func TestFirstEventIsSentOnceResolved(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", nil)
	assert.Equal(t, []string{"codex-user-prompt"}, h.api.slugs())
	assert.Equal(t, 1, h.api.count("POST /triggers/"), "the event that found no id")
	require.Len(t, h.api.triggers, 9)
	require.Len(t, h.api.groups, 1)
	assert.Equal(t, "Codex", h.api.groups[0].Name)
	for _, tr := range h.api.triggers {
		assert.Equal(t, tr.Name, tr.Slug)
		require.NotNil(t, tr.GroupID)
		assert.Equal(t, h.api.groups[0].ID, *tr.GroupID)
	}
	info, err := os.Stat(theStore(h).cacheFile())
	require.NoError(t, err)
	assert.EqualValues(t, 0o600, info.Mode().Perm())

	requests := len(h.api.requests)
	h.hook("UserPromptSubmit", nil)
	assert.Len(t, h.api.requests, requests+1, "a cached trigger costs one request")
}

func TestExistingTriggersAndGroups(t *testing.T) {
	h := newHarness(t)
	h.api.pageSize = 2
	mine, other := uuid.NewString(), uuid.NewString()
	h.api.groups = []remoteGroup{{ID: mine, Name: "codex"}}
	for range 5 {
		h.api.triggers = append(h.api.triggers, fakeTrigger{ID: uuid.NewString(), Slug: "x" + uuid.NewString()[:6], Name: uuid.NewString()})
	}
	h.api.triggers = append(h.api.triggers,
		fakeTrigger{ID: uuid.NewString(), Slug: "codex-user-prompt", Name: "Prompts", GroupID: &other},
		fakeTrigger{ID: uuid.NewString(), Slug: "", Name: "codex-tool-use"}) // by name, ungrouped
	h.hook("UserPromptSubmit", nil)

	assert.Len(t, h.api.triggers, 5+9, "nothing is created twice, on any page")
	assert.Len(t, h.api.groups, 1, "found case-insensitively")
	assert.Equal(t, other, *h.api.triggers[5].GroupID, "never moved")
	assert.Equal(t, mine, *h.api.triggers[6].GroupID, "attached")
	assert.Equal(t, 1, h.api.count("PATCH"))
}

func TestGroupForbiddenOrDisabled(t *testing.T) {
	for name, setup := range map[string]func(*harness){
		"no group scope": func(h *harness) { h.api.status["GET /groups"] = 403 },
		"disabled":       func(h *harness) { h.config(m{"group": ""}) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			setup(h)
			h.hook("UserPromptSubmit", nil)
			assert.Equal(t, []string{"codex-user-prompt"}, h.api.slugs())
			assert.Len(t, h.api.triggers, 9)
			assert.Empty(t, h.api.groups)
			assert.Zero(t, h.api.count("PATCH"))
			if name == "disabled" {
				assert.Zero(t, h.api.count("GET /groups"))
			}
		})
	}
}

func TestFailedListNeverCreates(t *testing.T) {
	for _, status := range []int{401, 403, 500, 302} {
		h := newHarness(t)
		h.api.status["GET /triggers"] = status
		h.hook("UserPromptSubmit", nil)
		h.hook("UserPromptSubmit", nil)
		assert.Zero(t, h.api.count("POST"), status)
		assert.Equal(t, 1, h.api.count("GET /triggers"), "throttled")
		assert.Contains(t, h.failLog(), "resolve")
	}
	t.Run("second page fails", func(t *testing.T) {
		h := newHarness(t)
		h.api.pageSize = 1
		h.api.triggers = []fakeTrigger{{ID: uuid.NewString(), Slug: "a1"}, {ID: uuid.NewString(), Slug: "a2"}}
		h.api.status["GET /triggers"] = 500
		h.hook("UserPromptSubmit", nil)
		assert.Zero(t, h.api.count("POST"))
	})
}

func TestConflictPicksTheExistingTrigger(t *testing.T) {
	h := newHarness(t)
	h.api.triggers = []fakeTrigger{{ID: uuid.NewString(), Slug: "codex-user-prompt", Name: "codex-user-prompt"}}
	d := &delivery{adapter: codex{}, s: loadSettings(codex{}), store: theStore(h)}
	d.client = d.s.newClient("", time.Second, time.Second)
	assert.Equal(t, h.api.triggers[0].ID, d.create("codex-user-prompt", ""))
}

func TestOneResolverAtATime(t *testing.T) {
	h := newHarness(t)
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.hook("UserPromptSubmit", nil)
		}()
	}
	wg.Wait()
	assert.Equal(t, 9, len(h.api.triggers))
	assert.Equal(t, 1, h.api.count("GET /triggers"))
	assert.Len(t, h.api.slugs(), 12, "no event is dropped while the resolver runs")
}

func TestDeletedTriggerIsResolvedAgain(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", nil)
	for i, tr := range h.api.triggers {
		if tr.Slug == "codex-user-prompt" {
			h.api.triggers = append(h.api.triggers[:i], h.api.triggers[i+1:]...)
			break
		}
	}
	h.hook("UserPromptSubmit", nil)
	assert.Len(t, h.api.slugs(), 2)
	assert.Len(t, h.api.triggers, 9)
}

func TestStaleCacheSendsThenRefreshes(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", nil)
	st := theStore(h)
	expire(t, st)
	unthrottle(t, st)
	h.api.requests = nil
	h.hook("UserPromptSubmit", nil)
	require.NotEmpty(t, h.api.requests)
	assert.Contains(t, h.api.requests[0], "/events")
	assert.Equal(t, 1, h.api.count("GET /triggers"))
	assert.False(t, st.read().stale())

	// A refresh that fails keeps the cache.
	expire(t, st)
	unthrottle(t, st)
	h.api.status["GET /triggers"] = 500
	h.hook("UserPromptSubmit", nil)
	assert.Len(t, st.read().Triggers, 9)
}

// A trigger of another account that has the slug of the hook is left where it
// is, as setup leaves it, and is no reason to create the group.
func TestSharedTriggerIsNotGrouped(t *testing.T) {
	h := newHarness(t)
	for _, slug := range (codex{}).Slugs() {
		h.api.triggers = append(h.api.triggers, fakeTrigger{ID: uuid.NewString(), Slug: slug, Name: slug,
			Foreign: slug == "codex-tool-use", GroupID: groupUnless(slug == "codex-tool-use")})
	}
	h.hook("UserPromptSubmit", nil)
	assert.Zero(t, h.api.count("PATCH /triggers/"))
	assert.Zero(t, h.api.count("GET /groups"))
	assert.Zero(t, h.api.count("POST /groups"))
	assert.Equal(t, []string{"codex-user-prompt"}, h.api.slugs())
	assert.Len(t, theStore(h).read().Triggers, 9)
}

// With one own trigger to group, the group is resolved: the one of another
// account is still not attached to it.
func TestOnlyOwnTriggerIsGrouped(t *testing.T) {
	h := newHarness(t)
	for _, slug := range (codex{}).Slugs() {
		foreign, own := slug == "codex-tool-use", slug == "codex-compact"
		h.api.triggers = append(h.api.triggers, fakeTrigger{ID: uuid.NewString(), Slug: slug, Name: slug,
			Foreign: foreign, GroupID: groupUnless(foreign || own)})
	}
	h.hook("UserPromptSubmit", nil)
	assert.Equal(t, 1, h.api.count("PATCH /triggers/"))
	assert.Equal(t, 1, h.api.count("PATCH /triggers/"+theStore(h).read().Triggers["codex-compact"]))
}

// Whose the triggers are is asked only when one of them may be grouped.
func TestRefreshAsksForOwnersOnlyToGroup(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", nil)
	before := h.api.count("GET /triggers")
	expire(t, theStore(h))
	unthrottle(t, theStore(h))
	h.hook("UserPromptSubmit", nil)
	assert.Equal(t, before+1, h.api.count("GET /triggers"))
}

func groupUnless(ungrouped bool) *string {
	if ungrouped {
		return nil
	}
	g := uuid.NewString()
	return &g
}
