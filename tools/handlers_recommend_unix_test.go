//go:build unix

package tools

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// setSearchTrap puts a named pipe called pnpm-workspace.yaml in dir. The
// recommendations do not show whether a tool searched a folder for service
// boundaries, but the search opens that file, and whoever opens the pipe waits
// for a writer that never comes.
func setSearchTrap(t *testing.T, dir string) {
	t.Helper()
	if err := syscall.Mkfifo(filepath.Join(dir, "pnpm-workspace.yaml"), 0o600); err != nil {
		t.Skipf("cannot create a named pipe here: %v", err)
	}
}

// recommendOrFail runs arch_recommend and fails with trapped when it does not
// come back.
func recommendOrFail(t *testing.T, h *HandlerRegistry, args ArchRecommendArgs, trapped string) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := h.archRecommend(t.Context(), args)
		done <- err
	}()
	select {
	case err := <-done:
		failOn(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal(trapped)
	}
}

// With a repo alias, args.Path is empty, and an empty path means the working
// directory of the server.
func TestArchRecommend_ByAliasStaysOutOfTheWorkingDirectory(t *testing.T) {
	h := newRegistryTestHandler(t)
	_, err := h.archRegistryAdd(t.Context(), ArchRegistryAddArgs{Path: writeFivePackages(t), Alias: "five"})
	failOn(t, err)

	workDir := t.TempDir()
	setSearchTrap(t, workDir)
	t.Chdir(workDir)

	recommendOrFail(t, h, ArchRecommendArgs{Repo: "five"},
		"arch_recommend read the working directory instead of the registered repo")
}

// No recommendation uses the service boundaries, so arch_recommend does not
// search for them. The scan does, for the topology, so the first call puts the
// scan in the cache before the trap is set.
func TestArchRecommend_DoesNotSearchForBoundaries(t *testing.T) {
	h := NewHandlerRegistry(testLogger())
	args := ArchRecommendArgs{Path: writeFivePackages(t)}
	_, err := h.archRecommend(t.Context(), args)
	failOn(t, err)

	setSearchTrap(t, args.Path)
	recommendOrFail(t, h, args, "arch_recommend searched for service boundaries")
}
