package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"
)

// Host is everything BeforeUp asks from the machine. Tests replace it.
type Host struct {
	Run    func(context.Context, string, ...string) ([]byte, error)
	Notes  func(context.Context, string, ...string) (stdout, stderr []byte, err error)
	Pipe   func(ctx context.Context, stdin []byte, command string, args ...string) ([]byte, error)
	Stat   func(string) (os.FileInfo, error)
	Free   func(string) (uint64, error)
	Getenv func(string) string
}

func realHost() Host {
	return Host{Run: run, Notes: runWithStderr, Pipe: runWithInput, Stat: os.Stat, Free: freeBytes, Getenv: os.Getenv}
}

const maxCommandOutput = 32 << 20

type boundedOutput struct{ data []byte }

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > maxCommandOutput-len(b.data) {
		return 0, errors.New("command output exceeds limit")
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

// Command output may contain secrets. Never log it or put it in a report.
func execute(ctx context.Context, stdin io.Reader, stderr io.Writer, command string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, command, args...)
	var output boundedOutput
	cmd.Stdout = &output
	cmd.Stderr = stderr
	cmd.Stdin = stdin
	// The Compose plugin is a child of docker and can keep its output open after
	// docker itself is killed. Without this, the time limit is not enforced.
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	return output.data, err
}

func run(ctx context.Context, command string, args ...string) ([]byte, error) {
	return execute(ctx, nil, io.Discard, command, args...)
}

func runWithStderr(ctx context.Context, command string, args ...string) ([]byte, []byte, error) {
	var notes boundedOutput
	out, err := execute(ctx, nil, &notes, command, args...)
	return out, notes.data, err
}

func runWithInput(ctx context.Context, stdin []byte, command string, args ...string) ([]byte, error) {
	return execute(ctx, bytes.NewReader(stdin), io.Discard, command, args...)
}
