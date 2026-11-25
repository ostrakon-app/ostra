package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/apiclient"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/client"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/faillog"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/output"
)

var (
	eventMeta         []string
	eventMetaStr      []string
	eventMetaJSON     string
	eventBatch        string
	eventAliasesFile  string
	eventHook         bool
	eventSync         bool
	eventStrict       bool
	eventPayloadStdin bool
	eventFailLog      string
	eventFailLogMax   int
	eventMaxBody      int
)

// stdin is the input of `--meta-json -`, `--batch -` and the detached child's
// payload. Tests swap it.
var stdin io.Reader = os.Stdin

// detachFn starts the background child of hook mode. Tests swap it.
var detachFn = spawnDetached

var eventsSendCmd = &cobra.Command{
	Use:   "send <trigger-or-alias>",
	Short: "Send an event (single or batch)",
	Long: `Send an event to a trigger. The argument is a trigger UUID or an alias
(ostra config set alias.<slug> <uuid>, or --aliases-file).

Metadata: --meta-json sets a JSON object ('-' reads stdin); --meta k=v adds
keys (a value that parses as JSON is sent typed, otherwise as a string);
--meta-str k=v forces a string. --meta and --meta-str keys win over --meta-json.

Hook mode (--hook) is for fire-and-forget senders: quiet, always exit 0,
failures appended to a capped log, send detached in the background.
--sync keeps the semantics in the foreground, --strict restores real exit codes.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if (eventSync || eventStrict) && !eventHook {
			return errors.New("--sync and --strict require --hook")
		}
		if eventHook {
			return runHookSend(cmd, args[0])
		}
		id, err := resolveTrigger(args[0])
		if err != nil {
			return err
		}
		if eventBatch != "" {
			return sendBatch(id)
		}
		return sendSingle(id)
	},
}

func initEventsSendFlags() {
	f := eventsSendCmd.Flags()
	f.StringArrayVar(&eventMeta, "meta", nil, "Metadata key=value (typed when the value is JSON, repeatable)")
	f.StringArrayVar(&eventMetaStr, "meta-str", nil, "Metadata key=value forced to a string (repeatable)")
	f.StringVar(&eventMetaJSON, "meta-json", "", "Metadata as a JSON object ('-' reads stdin)")
	f.StringVar(&eventBatch, "batch", "", "Batch file path (JSON), '-' reads stdin")
	f.StringVar(&eventAliasesFile, "aliases-file", "", "External {slug: uuid} map (JSON or YAML)")
	f.BoolVar(&eventHook, "hook", false, "Fire-and-forget: quiet, exit 0, failures logged, sent in the background")
	f.BoolVar(&eventSync, "sync", false, "With --hook: run in the foreground")
	f.BoolVar(&eventStrict, "strict", false, "With --hook: foreground, real exit codes (failures still logged)")
	f.StringVar(&eventFailLog, "fail-log", "", "With --hook: failure log path (default $XDG_STATE_HOME/ostra/failed.log)")
	f.IntVar(&eventFailLogMax, "fail-log-max-lines", 0, "With --hook: failure log line cap (default 200)")
	f.IntVar(&eventMaxBody, "max-body", 0, "With --hook: body size cap in bytes before truncation (default 4096)")
	f.BoolVar(&eventPayloadStdin, "payload-stdin", false, "internal: read the final event body from stdin")
	_ = f.MarkHidden("payload-stdin")
}

// resolveTrigger maps an alias to its UUID. A UUID passes through unchanged and
// an unknown slug fails before any network call. Aliases from --aliases-file
// (or aliases_file) override the ones in config.yaml.
func resolveTrigger(arg string) (string, error) {
	if _, err := uuid.Parse(arg); err == nil {
		return arg, nil
	}
	aliases := make(map[string]string, len(cfg.Aliases))
	for k, v := range cfg.Aliases {
		aliases[k] = v
	}
	path := cfg.AliasesFile
	if eventAliasesFile != "" {
		path = eventAliasesFile
	}
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read aliases file: %w", err)
		}
		// YAML is a superset of JSON, so one decoder reads both.
		var fromFile map[string]string
		if err := yaml.Unmarshal(data, &fromFile); err != nil {
			return "", fmt.Errorf("parse aliases file: %w", err)
		}
		for k, v := range fromFile {
			aliases[k] = v
		}
	}
	id, ok := aliases[arg]
	if !ok {
		return "", fmt.Errorf("unknown trigger alias %q — pass a UUID or run ostra config set alias.%s <uuid>", arg, arg)
	}
	if _, err := uuid.Parse(id); err != nil {
		return "", fmt.Errorf("alias %q points to %q, which is not a UUID", arg, id)
	}
	return id, nil
}

// parseMeta merges --meta-json, --meta and --meta-str. --meta and --meta-str
// keys win over --meta-json keys.
func parseMeta(metaJSON string, meta, metaStr []string) (map[string]json.RawMessage, error) {
	out := make(map[string]json.RawMessage)

	if metaJSON != "" {
		raw := []byte(metaJSON)
		if metaJSON == "-" {
			var err error
			if raw, err = io.ReadAll(stdin); err != nil {
				return nil, fmt.Errorf("read --meta-json from stdin: %w", err)
			}
		}
		if !strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
			return nil, errors.New("--meta-json must be a JSON object")
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("parse --meta-json: %w", err)
		}
	}

	for _, m := range meta {
		k, v, err := splitKV(m)
		if err != nil {
			return nil, err
		}
		if json.Valid([]byte(v)) {
			out[k] = json.RawMessage(v)
		} else {
			out[k], _ = json.Marshal(v)
		}
	}
	for _, m := range metaStr {
		k, v, err := splitKV(m)
		if err != nil {
			return nil, err
		}
		out[k], _ = json.Marshal(v)
	}
	return out, nil
}

func splitKV(m string) (string, string, error) {
	k, v, ok := strings.Cut(m, "=")
	if !ok || k == "" {
		return "", "", fmt.Errorf("invalid metadata format %q — use key=value", m)
	}
	return k, v, nil
}

// buildEventBody assembles the single-event request body. In hook mode it adds
// host and ts (unless provided) and replaces an oversized body by a stub.
func buildEventBody(hook bool, maxBody int) ([]byte, error) {
	if eventMetaJSON == "-" && eventBatch == "-" {
		return nil, errors.New("--meta-json - and --batch - cannot both read stdin")
	}
	meta, err := parseMeta(eventMetaJSON, eventMeta, eventMetaStr)
	if err != nil {
		return nil, err
	}
	if hook {
		addHookMeta(meta)
	}

	var body apiclient.DtoCreateEventRequest
	if len(meta) > 0 {
		raw, err := json.Marshal(meta)
		if err != nil {
			return nil, err
		}
		body.Metadata = (*json.RawMessage)(&raw)
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	if hook && maxBody > 0 && len(data) > maxBody {
		stub := map[string]any{"truncated": true, "original_bytes": len(data)}
		for _, k := range []string{"host", "ts"} {
			if v, ok := meta[k]; ok {
				stub[k] = v
			}
		}
		stubMeta, _ := json.Marshal(stub)
		return json.Marshal(apiclient.DtoCreateEventRequest{Metadata: (*json.RawMessage)(&stubMeta)})
	}
	return data, nil
}

func addHookMeta(meta map[string]json.RawMessage) {
	if _, ok := meta["host"]; !ok {
		host, _ := os.Hostname()
		meta["host"], _ = json.Marshal(host)
	}
	if _, ok := meta["ts"]; !ok {
		meta["ts"], _ = json.Marshal(time.Now().UTC().Format(time.RFC3339))
	}
}

func sendSingle(triggerID string) error {
	body, err := buildEventBody(false, 0)
	if err != nil {
		return err
	}
	httpResp, err := respond(nil)(api.PostTriggersIDEventsWithBody(bg, triggerID, nil, "application/json", bytes.NewReader(body)))
	if err != nil {
		return err
	}
	if !httpResp.OK() {
		return handleAPIError(httpResp)
	}

	if outFormat == "json" {
		payload := json.RawMessage(httpResp.Body)
		if !json.Valid(payload) {
			payload = json.RawMessage("{}")
		}
		return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteObject(payload)
	}
	if !flagQuiet {
		fmt.Println("Event sent.")
	}
	return nil
}

func sendBatch(triggerID string) error {
	var data []byte
	var err error
	if eventBatch == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(eventBatch)
	}
	if err != nil {
		return fmt.Errorf("read batch input: %w", err)
	}

	var batch apiclient.DtoCreateBatchEventRequest
	if err := json.Unmarshal(data, &batch); err != nil {
		return fmt.Errorf("parse batch input: %w", err)
	}

	var resp apiclient.DtoBatchEventResponse
	httpResp, err := respond(&resp)(api.PostTriggersIDEventsBatch(bg, triggerID, nil, batch))
	if err != nil {
		return err
	}
	if !httpResp.OK() {
		return handleAPIError(httpResp)
	}

	switch outFormat {
	case "json":
		f := output.NewJSONFormatter(os.Stdout, flagQuiet)
		return f.WriteObject(resp)
	default:
		fmt.Printf("Accepted %d/%d events\n", resp.Accepted, resp.Total)
		return nil
	}
}

// runHookSend implements --hook. Every failure is appended to the failure log
// and swallowed, except with --strict. Without --sync/--strict the send is
// handed to a detached child (this binary re-run with the hidden
// --payload-stdin --hook --sync flags) and the parent returns immediately.
func runHookSend(cmd *cobra.Command, arg string) error {
	flagQuiet = true
	logPath, maxLines, maxBody := hookSettings(cmd)

	fail := func(trigger string, err error) error {
		_ = faillog.Append(logPath, maxLines, trigger, err.Error())
		if eventStrict {
			return err
		}
		return nil
	}

	if eventBatch != "" {
		return fail(arg, errors.New("--hook does not support --batch"))
	}
	id, err := resolveTrigger(arg)
	if err != nil {
		return fail(arg, err)
	}

	var body []byte
	if eventPayloadStdin {
		if body, err = io.ReadAll(stdin); err != nil {
			return fail(id, fmt.Errorf("read payload from stdin: %w", err))
		}
	} else if body, err = buildEventBody(true, maxBody); err != nil {
		return fail(id, err)
	}

	if !eventSync && !eventStrict && !eventPayloadStdin {
		spec := detachSpec{Args: childArgs(cmd, id), Env: childEnv(), Payload: body}
		if err := detachFn(spec); err != nil {
			return fail(id, fmt.Errorf("detach: %w", err))
		}
		return nil
	}

	httpResp, err := respond(nil)(api.PostTriggersIDEventsWithBody(bg, id, nil, "application/json", bytes.NewReader(body)))
	if err != nil {
		return fail(id, err)
	}
	if !httpResp.OK() {
		apiErr := handleAPIError(httpResp)
		if err := fail(id, fmt.Errorf("HTTP %d: %w", httpResp.StatusCode, apiErr)); err != nil {
			// Strict: keep the exitError reachable for the exit code.
			return apiErr
		}
	}
	return nil
}

func hookSettings(cmd *cobra.Command) (path string, maxLines, maxBody int) {
	path = faillog.DefaultPath()
	if cfg.FailLog != "" {
		path = cfg.FailLog
	}
	if cmd.Flags().Changed("fail-log") {
		path = eventFailLog
	}
	maxLines, maxBody = cfg.FailLogMaxLines, cfg.MaxBodyBytes
	if cmd.Flags().Changed("fail-log-max-lines") {
		maxLines = eventFailLogMax
	}
	if cmd.Flags().Changed("max-body") {
		maxBody = eventMaxBody
	}
	return path, maxLines, maxBody
}

// childArgs rebuilds the command line of the detached child: the resolved
// trigger plus the connection and log flags the caller set. The key never goes
// on argv (see childEnv).
func childArgs(cmd *cobra.Command, triggerID string) []string {
	args := []string{"events", "send", triggerID, "--hook", "--sync", "--payload-stdin"}
	for _, name := range []string{"endpoint", "api-key-file", "timeout", "connect-timeout", "fail-log", "fail-log-max-lines"} {
		if f := cmd.Flags().Lookup(name); f != nil && f.Changed {
			args = append(args, "--"+name+"="+f.Value.String())
		}
	}
	return args
}

// childEnv hands the --api-key flag to the child through the environment.
func childEnv() []string {
	if flagAPIKey != "" {
		return []string{"OSTRA_API_KEY=" + flagAPIKey}
	}
	return nil
}

// exitCodeFor maps an error returned by a command to the process exit code.
func exitCodeFor(err error) int {
	var ee *exitError
	switch {
	case errors.As(err, &ee):
		return ee.code
	case errors.Is(err, client.ErrTimeout):
		return client.ExitTimeout
	default:
		return 1
	}
}
