//go:build unix

package mcpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func detachSession() error {
	_, err := syscall.Setsid()
	return err
}

func TestSubprocessCancellationKillsProcessGroupGrandchildren(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	executor := SubprocessExecutor{
		Path: os.Args[0],
		Env: append(os.Environ(),
			"GO_WANT_MCP_HELPER=1",
			"GO_MCP_HELPER_TREE=1",
			"GO_MCP_HELPER_PID_FILE="+pidFile,
		),
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := startCancellableExecute(t, ctx, cancel, executor)

	grandchildPID := waitForPIDFile(t, pidFile)
	t.Cleanup(func() { _ = syscall.Kill(grandchildPID, syscall.SIGKILL) })
	if err := syscall.Kill(grandchildPID, 0); err != nil {
		t.Fatalf("SIGTERM-ignoring grandchild was not alive before cancellation: %v", err)
	}
	select {
	case err := <-result:
		t.Fatalf("Execute returned before cancellation: %v", err)
	default:
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Execute error = %v, want context.Canceled", err)
		}
	case <-time.After(helperDeadline):
		t.Fatal("subprocess executor did not return after cancellation")
	}
	waitForProcessExit(t, grandchildPID)
}

func TestSubprocessCancellationBoundsDetachedPipeHolderWait(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "detached.pid")
	executor := SubprocessExecutor{
		Path: os.Args[0],
		Env: append(os.Environ(),
			"GO_WANT_MCP_HELPER=1",
			"GO_MCP_HELPER_DETACHED_TREE=1",
			"GO_MCP_HELPER_PID_FILE="+pidFile,
		),
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := startCancellableExecute(t, ctx, cancel, executor)

	detachedPID := waitForPIDFile(t, pidFile)
	t.Cleanup(func() { _ = syscall.Kill(detachedPID, syscall.SIGKILL) })
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Execute error = %v, want context.Canceled", err)
		}
	case <-time.After(helperDeadline):
		t.Fatal("subprocess executor waited indefinitely on detached inherited pipes")
	}
	if err := syscall.Kill(detachedPID, 0); err != nil {
		t.Fatalf("detached pipe holder was not alive during WaitDelay test: %v", err)
	}
	if err := syscall.Kill(detachedPID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill detached pipe holder: %v", err)
	}
	waitForProcessExit(t, detachedPID)
}

// startCancellableExecute runs executor.Execute in the background. Its cleanup
// cancels the call and waits for it, so a test that fails before cancelling
// still has the executor kill the helper tree instead of orphaning it.
func startCancellableExecute(t *testing.T, ctx context.Context, cancel context.CancelFunc, executor SubprocessExecutor) <-chan error {
	t.Helper()
	result := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_, err := executor.Execute(ctx, []string{"-test.run=^TestMCPHelperProcess$"})
		result <- err
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(helperDeadline):
		}
	})
	return result
}

func waitForProcessExit(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(helperDeadline)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if err != nil {
			t.Fatalf("probe grandchild %d: %v", pid, err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("grandchild %d remained alive after process-group cancellation", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
