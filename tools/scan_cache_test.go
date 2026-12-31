package tools

import (
	"context"
	"testing"

	"github.com/olgasafonova/ridge/internal/registry"
)

// callerGone are the two ways in which the caller, and not a limit of the scan,
// ends a scan early.
var callerGone = map[string]func(*testing.T) context.Context{
	"cancelled": func(t *testing.T) context.Context {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		return ctx
	},
	"deadline of the caller passed": timeIsUp,
}

// The cache key holds the limits of the scan. A scan that the caller ended is
// smaller than those limits allow, so the next call must not get it.
func TestCachedScan_ForgetsAScanThatTheCallerEnded(t *testing.T) {
	dir := writeFivePackages(t)
	for name, gone := range callerGone {
		t.Run(name, func(t *testing.T) {
			h := NewHandlerRegistry(testLogger())
			_, err := h.archMetrics(gone(t), ArchMetricsArgs{Path: dir})
			failOn(t, err)

			res, err := h.archScan(t.Context(), ArchScanArgs{Path: dir})
			failOn(t, err)
			if res.Truncated || res.NodeCount != 5 {
				t.Errorf("want the complete scan with 5 nodes, got %d nodes, truncated=%t", res.NodeCount, res.Truncated)
			}
		})
	}
}

// The registry shows the counts of the last scan. The second call asks for one
// worker, so the complete scan in the cache does not answer it.
func TestCachedScan_ByAliasKeepsTheCountsWhenTheCallerEndedTheScan(t *testing.T) {
	dir := writeFivePackages(t)
	for name, gone := range callerGone {
		t.Run(name, func(t *testing.T) {
			h := newRegistryTestHandler(t)
			_, err := h.archRegistryAdd(t.Context(), ArchRegistryAddArgs{Path: dir, Alias: "five"})
			failOn(t, err)
			_, err = h.archMetrics(t.Context(), ArchMetricsArgs{Repo: "five"})
			failOn(t, err)

			_, err = h.archMetrics(gone(t), ArchMetricsArgs{Repo: "five", ScanControl: ScanControl{Workers: 1}})
			failOn(t, err)
			entry, err := h.repoRegistry.Get(registry.Alias("five"))
			failOn(t, err)
			if entry.NodeCount != 5 || entry.Topology != "monolith" {
				t.Errorf("the registry took over the scan that was ended: %d nodes, topology %q", entry.NodeCount, entry.Topology)
			}
		})
	}
}

// A scan that reached its own limit is what its cache key says.
func TestCachedScan_KeepsAScanCutByItsOwnLimit(t *testing.T) {
	h := NewHandlerRegistry(testLogger())
	_, err := h.archMetrics(t.Context(), ArchMetricsArgs{Path: writeFivePackages(t), ScanControl: ScanControl{MaxFiles: 2}})
	failOn(t, err)
	if got := h.cache.Len(); got != 1 {
		t.Errorf("want the cut scan in the cache, got %d entries", got)
	}
}
