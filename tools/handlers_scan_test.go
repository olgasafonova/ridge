package tools

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olgasafonova/ridge/internal/scanner"
)

// TestArchScan_MutualExclusion verifies the validation rule:
// passing both path and paths returns a descriptive error.
func TestArchScan_MutualExclusion(t *testing.T) {
	h := NewHandlerRegistry(testLogger())

	_, err := h.archScan(context.Background(), ArchScanArgs{
		Path:  "/some/path",
		Paths: []string{"/other/path"},
	})
	if err == nil {
		t.Fatal("expected error when both path and paths are set, got nil")
	}
	want := "use either path or paths, not both"
	if err.Error() != want {
		t.Errorf("error = %q; want %q", err.Error(), want)
	}
}

// TestArchScan_MutualExclusion_RepoAndPaths verifies repo + paths is also rejected.
func TestArchScan_MutualExclusion_RepoAndPaths(t *testing.T) {
	h := NewHandlerRegistry(testLogger())

	_, err := h.archScan(context.Background(), ArchScanArgs{
		Repo:  "myrepo",
		Paths: []string{"/some/path"},
	})
	if err == nil {
		t.Fatal("expected error when both repo and paths are set, got nil")
	}
	want := "use either path or paths, not both"
	if err.Error() != want {
		t.Errorf("error = %q; want %q", err.Error(), want)
	}
}

// include_tests reaches the scanner, and a scan with tests is cached apart
// from one without.
func TestScanControl_IncludeTests(t *testing.T) {
	without := ScanControl{}.toScanOptions()
	with := ScanControl{IncludeTests: true}.toScanOptions()
	if without.IncludeTests || !with.IncludeTests {
		t.Fatalf("IncludeTests = %v and %v, want false and true", without.IncludeTests, with.IncludeTests)
	}
	if scanOptsKey(without) == scanOptsKey(with) {
		t.Fatalf("cache key %q is the same with and without tests", scanOptsKey(with))
	}
}

// A scan cut by a short timeout must not answer the call that raises it.
func TestCachedScan_RaisingTheTimeoutScansAgain(t *testing.T) {
	dir := writeFivePackages(t)
	h := NewHandlerRegistry(testLogger())

	cut, err := h.cachedScan(t.Context(), dir, "", scanner.ScanOptions{Timeout: time.Nanosecond})
	if !errors.Is(err, scanner.ErrLimitReached) || !cut.Truncated {
		t.Fatalf("a timeout of 1 ns should cut the scan, got error %v", err)
	}
	full, err := h.cachedScan(t.Context(), dir, "", scanner.ScanOptions{Timeout: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if full.Truncated || full.Stats.FilesAnalyzed != 5 {
		t.Errorf("want a complete scan of 5 files, got truncated=%v with %d files", full.Truncated, full.Stats.FilesAnalyzed)
	}
}

// Scan is the route the command-line mode takes into arch_scan.
func TestScan_SameChecksAsArchScan(t *testing.T) {
	h := NewHandlerRegistry(testLogger())
	_, err := h.Scan(context.Background(), ArchScanArgs{Path: "/a", Paths: []string{"/b"}})
	if err == nil {
		t.Fatal("Scan accepted both path and paths")
	}
}
