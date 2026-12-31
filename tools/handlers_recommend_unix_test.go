//go:build unix

package tools

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The recommendations do not show which files a tool read, so these tests put a
// trap in the folder: a named pipe with the name of a file that a search opens.
// Whoever opens the pipe waits for a writer that never comes.
const (
	boundaryTrap = "pnpm-workspace.yaml" // opened by the search for service boundaries
	configTrap   = "tsconfig.json"       // opened by the config check of arch_validate
)

func setTrap(t *testing.T, dir, name string) {
	t.Helper()
	if err := syscall.Mkfifo(filepath.Join(dir, name), 0o600); err != nil {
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
	setTrap(t, workDir, boundaryTrap)
	t.Chdir(workDir)

	recommendOrFail(t, h, ArchRecommendArgs{Repo: "five"},
		"arch_recommend read the working directory instead of the registered repo")
}

// No recommendation uses the service boundaries or the config check, so
// arch_recommend does not walk the tree for them. The scan does search for
// boundaries, so the first call puts it in the cache before the trap is set.
func TestArchRecommend_ReadsNothingBesideTheScan(t *testing.T) {
	for _, trap := range []string{boundaryTrap, configTrap} {
		t.Run(trap, func(t *testing.T) {
			t.Parallel()
			h := NewHandlerRegistry(testLogger())
			args := ArchRecommendArgs{Path: writeFivePackages(t)}
			_, err := h.archRecommend(t.Context(), args)
			failOn(t, err)

			setTrap(t, args.Path, trap)
			recommendOrFail(t, h, args, "arch_recommend opened "+trap+" after the scan")
		})
	}
}
