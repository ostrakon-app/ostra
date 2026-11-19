package main

import (
	"fmt"
	"os"
	"os/exec"
	"time"
)

// detachSpec describes the background child of hook mode.
type detachSpec struct {
	Args    []string
	Env     []string
	Payload []byte
}

// spawnDetached re-runs this binary in its own session (Setsid on unix) with
// the event body on its stdin, then returns without waiting. The body goes
// through an os.Pipe. The parent closes its read end right after Start, so a
// child that dies makes the write fail instead of hang, and the write has a
// deadline: a body larger than the pipe buffer (an uncapped --max-body 0) waits
// for the child to read it, for at most detachWriteTimeout. On a write failure
// the child is killed.
func spawnDetached(spec detachSpec) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("create pipe: %w", err)
	}
	defer w.Close()

	c := exec.Command(exe, spec.Args...)
	c.Stdin = r
	c.Env = append(os.Environ(), spec.Env...)
	c.SysProcAttr = detachAttr()
	err = c.Start()
	r.Close()
	if err != nil {
		return fmt.Errorf("start child: %w", err)
	}
	_ = w.SetWriteDeadline(time.Now().Add(detachWriteTimeout))
	if _, err := w.Write(spec.Payload); err != nil {
		_ = c.Process.Kill()
		_ = c.Process.Release()
		return fmt.Errorf("write payload: %w", err)
	}
	return c.Process.Release()
}

const detachWriteTimeout = 2 * time.Second
