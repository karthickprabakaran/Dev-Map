package sysexec

import (
	"context"
	"strings"
	"testing"
)

func TestSystemRunnerCapturesOutput(t *testing.T) {
	out, err := System.Run(context.Background(), "echo", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "hello" {
		t.Errorf("output = %q", out)
	}
}

// Tools such as lsof exit non-zero when some handles were unreadable while
// still printing everything they did find; that output is worth keeping.
func TestSystemRunnerKeepsPartialOutputOnFailure(t *testing.T) {
	out, err := System.Run(context.Background(), "sh", "-c", "echo partial; exit 1")
	if err != nil {
		t.Fatalf("partial output was discarded: %v", err)
	}
	if strings.TrimSpace(string(out)) != "partial" {
		t.Errorf("output = %q", out)
	}
}

func TestSystemRunnerReportsTotalFailure(t *testing.T) {
	if _, err := System.Run(context.Background(), "sh", "-c", "echo boom >&2; exit 1"); err == nil {
		t.Error("Run() hid a complete failure")
	}
	if _, err := System.Run(context.Background(), "definitely-not-a-command-12345"); err == nil {
		t.Error("Run() hid a missing command")
	}
}

func TestSystemRunnerHonorsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := System.Run(ctx, "sleep", "5"); err == nil {
		t.Error("Run() ignored a cancelled context")
	}
}

func TestStaticRunner(t *testing.T) {
	runner := Static(map[string][]byte{"lsof": []byte("canned")})
	out, err := runner.Run(context.Background(), "lsof")
	if err != nil || string(out) != "canned" {
		t.Errorf("Run() = %q, %v", out, err)
	}
	if _, err := runner.Run(context.Background(), "ps"); err == nil {
		t.Error("Static() answered for a command it has no output for")
	}
}
