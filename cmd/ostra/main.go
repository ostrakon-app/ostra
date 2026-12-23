package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/config"
	"github.com/ostrakon-app/ostra/internal/faillog"
	"github.com/ostrakon-app/ostra/internal/output"
)

// Version, Commit and BuildDate are set at build time via -ldflags. When Version
// is left at "dev" (go install, go build), buildInfo falls back to the Go build
// info embedded in the binary.
var (
	Version   = "dev"
	Commit    = ""
	BuildDate = ""
)

func main() {
	if !quietHook(os.Args[1:]) && !agentHook(os.Args[1:]) {
		warnLegacyName(os.Args[0], os.Stderr)
	}
	os.Exit(run(os.Args[1:]))
}

// warnLegacyName prints a deprecation notice on w when the binary is invoked
// under its former name (a bctl symlink or copy of ostra shipped for the
// transition). It goes to stderr so stdout stays machine readable.
func warnLegacyName(argv0 string, w io.Writer) {
	name := strings.TrimSuffix(filepath.Base(argv0), ".exe")
	if name == "bctl" {
		fmt.Fprintln(w, "bctl is deprecated and will be removed: it was renamed to ostra. Use `ostra` instead.")
	}
}

// quietHook reports whether the command line is `events send --hook` without
// --strict: the mode that must print nothing on stderr, deprecation notices
// included (a hook runs inside another tool, and its failures go to the failure
// log). With --strict the notices stay visible, as strict stays verbose on error.
func quietHook(args []string) bool {
	hook, strict := hookMode(args)
	return hook && !strict
}

// run executes ostra and returns the exit code. With `events send --hook` and no
// --strict it returns 0 whatever happens (config load, flag parsing, argument
// validation, panic): the failure goes to the failure log instead.
func run(args []string) (code int) {
	hook, strict := hookMode(args)
	agent := agentHook(args)
	swallow := hook && !strict || agent
	logFailure := func(err error) {
		if agent {
			logAgentHookFailure("invalid command line or internal error")
			return
		}
		logHookFailure(args, err)
	}
	if swallow {
		defer func() {
			if r := recover(); r != nil {
				logFailure(fmt.Errorf("panic: %v", r))
				code = 0
			}
		}()
	}

	cfg = nil
	rootCmd.SetArgs(markInvitationTokens(args))
	err := rootCmd.Execute()
	if err == nil {
		return 0
	}
	if swallow {
		logFailure(err)
		return 0
	}

	var ee *exitError
	switch {
	case errors.As(err, &ee):
		if !ee.silent {
			output.PrintError(outFormat, ee.code, ee.errCode, ee.message)
		}
	case errors.Is(err, client.ErrTimeout):
		output.PrintError(outFormat, client.ExitTimeout, "timeout", err.Error())
	default:
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
	}
	return exitCodeFor(err)
}

// hookMode scans raw args for `events send ... --hook/--strict`, so it works
// even when cobra cannot parse the command line.
func hookMode(args []string) (hook, strict bool) {
	var sawEvents, sawSend bool
	for _, a := range args {
		if a == "--" {
			break
		}
		switch {
		case a == "events":
			sawEvents = true
		case a == "send" && sawEvents:
			sawSend = true
		case a == "--hook" || a == "--hook=true":
			hook = true
		case a == "--strict" || a == "--strict=true":
			strict = true
		}
	}
	return hook && sawSend, strict
}

// scanFlag returns the value of --name (as --name=v or --name v) in args.
func scanFlag(args []string, name string) (string, bool) {
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--"+name+"="); ok {
			return v, true
		}
		if a == "--"+name && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

// logHookFailure is the best-effort failure log for errors that surface before
// runHookSend runs. It never fails the process.
func logHookFailure(args []string, err error) {
	path, maxLines := faillog.DefaultPath(), config.DefaultFailLogMaxLines
	if cfg != nil {
		if cfg.FailLog != "" {
			path = cfg.FailLog
		}
		maxLines = cfg.FailLogMaxLines
	}
	if v, ok := scanFlag(args, "fail-log"); ok && v != "" {
		path = v
	}
	if v, ok := scanFlag(args, "fail-log-max-lines"); ok {
		if n, perr := strconv.Atoi(v); perr == nil {
			maxLines = n
		}
	}
	trigger := "-"
	for i, a := range args {
		if a == "send" && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			trigger = args[i+1]
			break
		}
	}
	_ = faillog.Append(path, maxLines, trigger, err.Error())
}
