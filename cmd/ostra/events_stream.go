package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/apiclient"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/client"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/stream"
)

var eventsStreamJSON, eventsStreamEvents bool

// streamOpts is the reconnect tuning of events stream. Tests shorten it.
var streamOpts stream.Options

// metaSummaryMax caps the metadata summary of a human line, in runes.
const metaSummaryMax = 100

var eventsStreamCmd = &cobra.Command{
	Use:   "stream [trigger-or-alias]",
	Short: "Follow events live (SSE)",
	Long: `Follow events live through the SSE endpoints.

Without argument it streams every trigger you can read stats on
(GET /events/stream, needs the trigger:stats scope on all triggers). With a
trigger UUID or alias it streams that trigger only (GET /events/stream/:id,
needs trigger:stats:<id>). Aliases resolve like in events send.

Human output is one line per event: time, trigger, metadata summary.
--json (or --output json, the default when stdout is piped) prints one JSON
object per line, as sent by the server, for jq. A batch ingest arrives as one
batch_event line carrying the event count.

--events switches to the per-event stream (?mode=events): one line per event
with its id, trigger, time and full metadata (--json), meant to debug hooks and
integrations like tail -f. The server caps it per connection (sse.event_stream_max_rate,
100 events/s by default): above the cap events are dropped, and a notice with the
count goes to stderr. A client that stays over the cap is disconnected and
reconnects. Events sent in the instant you connect can be missed.

On a network drop or a server restart the stream reconnects with a growing
delay (1s to 30s); notices go to stderr. The server does not number its
frames, so events emitted while disconnected are not replayed (Last-Event-ID is
not supported, also with --events).
Ctrl+C stops the stream with exit code 0.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "/events/stream"
		var fallback string
		if len(args) == 1 {
			id, err := resolveTrigger(args[0])
			if err != nil {
				return err
			}
			path += "/" + id
			fallback = args[0]
		}

		ctx := cmd.Context()
		if ctx == nil {
			ctx = context.Background()
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()

		asJSON := eventsStreamJSON || outFormat == "json"
		names := &triggerNames{cache: map[string]string{}, fallback: fallback}

		var query map[string]string
		if eventsStreamEvents {
			query = map[string]string{"mode": "events"}
		}
		open := func(ctx context.Context, lastID string) (*http.Response, error) {
			return apiClient.Stream(ctx, path, query, lastID)
		}
		handle := func(ev stream.Event) error {
			if ev.Type == "dropped" {
				return noticeDropped(ev.Data)
			}
			if ev.Type != "event" {
				// connected and heartbeat frames are protocol noise.
				return nil
			}
			return printStreamEvent(ev.Data, asJSON, names)
		}

		opts := streamOpts
		opts.OnRetry = func(cause error, wait time.Duration) {
			if !flagQuiet {
				fmt.Fprintf(os.Stderr, "stream lost (%v), reconnecting in %s\n", cause, wait)
			}
		}

		err := stream.Follow(ctx, open, handle, opts)
		var se *stream.StatusError
		if errors.As(err, &se) {
			herr := handleAPIError(&client.Response{StatusCode: se.Status, Body: se.Body})
			var ee *exitError
			if se.Status == http.StatusUnauthorized && errors.As(herr, &ee) {
				ee.message += " (run `ostra auth login` to sign in again)"
			}
			return herr
		}
		return err
	},
}

// noticeDropped tells on stderr how many events the server did not deliver.
func noticeDropped(data string) error {
	var d struct {
		Dropped int64 `json:"dropped"`
	}
	if json.Unmarshal([]byte(data), &d) != nil || d.Dropped == 0 || flagQuiet {
		return nil
	}
	_, err := fmt.Fprintf(os.Stderr, "server dropped %d events (rate cap, see sse.event_stream_max_rate)\n", d.Dropped)
	return err
}

// streamMessage is the subset of BroadcastMessage / BatchBroadcastMessage the
// CLI reads.
type streamMessage struct {
	Type       string          `json:"type"`
	TriggerID  string          `json:"trigger_id"`
	EventTime  time.Time       `json:"event_time"`
	EventCount int             `json:"event_count"`
	Metadata   json.RawMessage `json:"metadata"`
}

func printStreamEvent(data string, asJSON bool, names *triggerNames) error {
	if asJSON {
		var buf bytes.Buffer
		if err := json.Compact(&buf, []byte(data)); err != nil {
			return nil // not JSON: not ours
		}
		buf.WriteByte('\n')
		_, err := os.Stdout.Write(buf.Bytes())
		return err
	}

	var m streamMessage
	if err := json.Unmarshal([]byte(data), &m); err != nil {
		return nil
	}
	var summary string
	switch m.Type {
	case "event":
		summary = summarizeMeta(m.Metadata)
	case "batch_event":
		summary = fmt.Sprintf("batch of %d events", m.EventCount)
	default:
		return nil
	}
	_, err := fmt.Fprintf(os.Stdout, "%s  %s  %s\n",
		m.EventTime.Local().Format("2006-01-02 15:04:05"), names.name(m.TriggerID), summary)
	return err
}

// summarizeMeta renders a metadata object as sorted `k=v` pairs (strings
// unquoted), capped at metaSummaryMax runes. Anything else is printed raw.
func summarizeMeta(raw json.RawMessage) string {
	var obj map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil {
		return truncateRunes(strings.TrimSpace(string(raw)), metaSummaryMax)
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := string(obj[k])
		var s string
		if json.Unmarshal(obj[k], &s) == nil {
			v = s
		}
		parts = append(parts, k+"="+v)
	}
	return truncateRunes(strings.Join(parts, " "), metaSummaryMax)
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-3]) + "..."
}

// triggerNames resolves trigger IDs to names for the human output, once per
// trigger. A failed lookup falls back to the argument (single-trigger stream)
// or the short ID, and is not retried.
type triggerNames struct {
	cache    map[string]string
	fallback string
}

func (n *triggerNames) name(id string) string {
	if v, ok := n.cache[id]; ok {
		return v
	}
	name := n.fallback
	if name == "" {
		name = id
		if len(name) > 8 {
			name = name[:8]
		}
	}
	var resp apiclient.DtoTriggerResponse
	if r, err := respond(&resp)(api.GetTriggersID(bg, id)); err == nil && r.StatusCode == http.StatusOK && resp.Name != "" {
		name = resp.Name
	}
	n.cache[id] = name
	return name
}

func init() {
	eventsStreamCmd.Flags().BoolVar(&eventsStreamEvents, "events", false, "Follow each event individually (id, metadata) instead of aggregated batches")
	eventsStreamCmd.Flags().BoolVar(&eventsStreamJSON, "json", false, "One JSON object per line (same as --output json)")
}
