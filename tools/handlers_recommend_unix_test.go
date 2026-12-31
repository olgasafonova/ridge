//go:build unix

package tools

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// With a repo alias, args.Path is empty, and an empty path means the working
// directory of the server. The recommendations do not show which folder was
// read, so the test puts a trap in the working directory: a named pipe called
// pnpm-workspace.yaml. Whoever opens it waits for a writer that never comes.
func TestArchRecommend_ByAliasStaysOutOfTheWorkingDirectory(t *testing.T) {
	h := newRegistryTestHandler(t)
	if _, err := h.archRegistryAdd(t.Context(), ArchRegistryAddArgs{Path: writeFivePackages(t), Alias: "five"}); err != nil {
		t.Fatal(err)
	}

	workDir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(workDir, "pnpm-workspace.yaml"), 0o600); err != nil {
		t.Skipf("cannot create a named pipe here: %v", err)
	}
	t.Chdir(workDir)

	done := make(chan error, 1)
	go func() {
		_, err := h.archRecommend(t.Context(), ArchRecommendArgs{Repo: "five"})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("arch_recommend read the working directory instead of the registered repo")
	}
}
