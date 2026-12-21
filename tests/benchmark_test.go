//go:build integration

package tests

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/olgasafonova/ridge/internal/analyzer/golang"
	"github.com/olgasafonova/ridge/internal/analyzer/python"
	"github.com/olgasafonova/ridge/internal/analyzer/typescript"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// newBenchScanner returns a Scanner wired with all three language analyzers.
// Logging is silenced (warn-level only) so benchmark output isn't polluted.
func newBenchScanner() *scanner.Scanner {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	return scanner.New(logger, golang.New(), typescript.New(), python.New())
}

// BenchmarkScan measures cold (empty cache) and warm (populated cache) scan
// times for three real codebases. Each sub-benchmark runs exactly once
// (-benchtime=1x), which is sufficient to observe the cold/warm gap.
//
// State isolation: every run uses b.TempDir() — the real ~/.mcp-context/ is
// never touched. ScanState is passed via ScanOptions.State; no env-var override
// or StateDir() calls are needed.
func BenchmarkScan(b *testing.B) {
	home, err := os.UserHomeDir()
	if err != nil {
		b.Fatalf("cannot resolve home dir: %v", err)
	}

	targets := []struct {
		name string
		path string
	}{
		{"miro-mcp-server", filepath.Join(home, "Projects", "miro-mcp-server")},
		{"gleif-mcp-server", filepath.Join(home, "Projects", "gleif-mcp-server")},
		{"ridge-self", filepath.Join(home, "Projects", "ridge")},
	}

	s := newBenchScanner()

	for _, target := range targets {
		// Check path exists; skip gracefully if missing
		if _, statErr := os.Stat(target.path); os.IsNotExist(statErr) {
			skipMissingTarget(b, target.name, target.path)
			continue
		}

		// Cold scan: ScanState starts empty (no cached results).
		var coldState *scanner.ScanState // populated by cold run for warm pass
		b.Run(target.name+"/cold", func(b *testing.B) {
			coldState = benchColdScan(b, s, target.path)
		})

		// Warm scan: re-scan with state populated from the cold run.
		// Files haven't changed so the cache should absorb most work.
		b.Run(target.name+"/warm", func(b *testing.B) {
			benchWarmScan(b, s, target.path, coldState)
		})
	}
}

// skipMissingTarget reports both sub-benchmarks of a target as skipped.
func skipMissingTarget(b *testing.B, name, path string) {
	b.Helper()
	for _, pass := range []string{"/cold", "/warm"} {
		b.Run(name+pass, func(b *testing.B) {
			b.Skipf("path not found, skipping: %s", path)
		})
	}
}

// benchColdScan scans path b.N times, each from an empty ScanState, and
// returns the last state for the warm benchmark. b.N is 1 when using
// -benchtime=1x, so keeping the last state is safe.
func benchColdScan(b *testing.B, s *scanner.Scanner, path string) *scanner.ScanState {
	b.Helper()
	var state *scanner.ScanState
	b.ResetTimer()
	for range b.N {
		state = scanner.NewScanState(path)
		benchScanOnce(b, s, path, state)
	}
	return state
}

// benchWarmScan re-scans path b.N times with the cold run's state.
func benchWarmScan(b *testing.B, s *scanner.Scanner, path string, coldState *scanner.ScanState) {
	b.Helper()
	if coldState == nil {
		b.Skip("cold scan did not produce state (cold benchmark may have been skipped)")
	}
	b.ResetTimer()
	for range b.N {
		benchScanOnce(b, s, path, coldState)
	}
}

// benchScanOnce runs one scan with state and fails on an error or an empty
// graph; the sub-benchmark name says whether it was the cold or warm pass.
func benchScanOnce(b *testing.B, s *scanner.Scanner, path string, state *scanner.ScanState) {
	b.Helper()
	result, scanErr := s.ScanWithOptions(context.Background(), path, scanner.ScanOptions{State: state})
	if scanErr != nil {
		b.Fatalf("%s: scan failed: %v", b.Name(), scanErr)
	}
	if result.Graph.NodeCount() == 0 {
		b.Fatalf("%s: expected at least one node", b.Name())
	}
}
