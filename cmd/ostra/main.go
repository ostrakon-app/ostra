package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/hokanosekai/becounted/api/internal/cli/client"
	"github.com/hokanosekai/becounted/api/internal/cli/config"
	"github.com/hokanosekai/becounted/api/internal/cli/faillog"
	"github.com/hokanosekai/becounted/api/internal/cli/output"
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
	os.Exit(run(os.Args[1:]))
}

// run executes bctl and returns the exit code. With `events send --hook` and no
// --strict it returns 0 whatever happens (config load, flag parsing, argument
// validation, panic): the failure goes to the failure log instead.
func run(args []string) (code int) {
	hook, strict := hookMode(args)
	swallow := hook && !strict
	if swallow {
		defer func() {
			if r := recover(); r != nil {
				logHookFailure(args, fmt.Errorf("panic: %v", r))
				code = 0
			}
		}()
	}

	cfg = nil
	rootCmd.SetArgs(args)
	err := rootCmd.Execute()
	if err == nil {
		return 0
	}
	if swallow {
		logHookFailure(args, err)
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
