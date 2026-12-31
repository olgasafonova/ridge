package tools

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olgasafonova/ridge/internal/drift"
	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/registry"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// Each entry gets the topology of its own commit: the second go.mod turns a
// monolith into a monorepo.
func TestArchHistory_ReportsTheTopologyOfEachCommit(t *testing.T) {
	repo := writeFivePackages(t)
	commitAll(t, repo, "one module")
	writeTestFile(t, repo, "tool/go.mod", "module example.com/tool\n\ngo 1.22\n")
	commitAll(t, repo, "a second module")

	newest, oldest := historyPair(t, NewHandlerRegistry(testLogger()), ArchHistoryArgs{Path: repo})
	if newest.Topology != "monorepo" || oldest.Topology != "monolith" {
		t.Errorf("want monolith, then monorepo; got %q, then %q", oldest.Topology, newest.Topology)
	}
}

// reportedTopology reads the topology from each other place that takes it from
// the scanned graph. Every call gets a new handler, so none of them can lean on
// an earlier arch_scan of the same path.
var reportedTopology = map[string]func(*testing.T, *HandlerRegistry) string{
	"arch_scan": func(t *testing.T, h *HandlerRegistry) string {
		res, err := h.archScan(t.Context(), ArchScanArgs{Repo: "five"})
		failOn(t, err)
		return res.Topology
	},
	"arch_snapshot file": func(t *testing.T, h *HandlerRegistry) string {
		res, err := h.archSnapshot(t.Context(), ArchSnapshotArgs{Repo: "five"})
		failOn(t, err)
		snap, err := drift.Load(filepath.Clean(res.File))
		failOn(t, err)
		return snap.Topology
	},
	"registry scan info": func(t *testing.T, h *HandlerRegistry) string {
		_, err := h.archMetrics(t.Context(), ArchMetricsArgs{Repo: "five"})
		failOn(t, err)
		entry, err := h.repoRegistry.Get(registry.Alias("five"))
		failOn(t, err)
		return entry.Topology
	},
	"arch_generate json": func(t *testing.T, h *HandlerRegistry) string {
		res, err := h.archGenerate(t.Context(), ArchGenerateArgs{Repo: "five", Format: "json"})
		failOn(t, err)
		var diagram struct{ Topology string }
		failOn(t, json.Unmarshal([]byte(res.Diagram), &diagram))
		return diagram.Topology
	},
	"arch_explain text": func(t *testing.T, h *HandlerRegistry) string {
		res, err := h.archExplain(t.Context(), ArchExplainArgs{Repo: "five"})
		failOn(t, err)
		_, after, _ := strings.Cut(res.Explanation, "Topology: ")
		topology, _, _ := strings.Cut(after, "\n")
		return topology
	},
}

func failOn(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestTopology_IsTheSameInEveryTool(t *testing.T) {
	for name, read := range reportedTopology {
		t.Run(name, func(t *testing.T) {
			h := newRegistryTestHandler(t)
			_, err := h.archRegistryAdd(t.Context(), ArchRegistryAddArgs{Path: writeFivePackages(t), Alias: "five"})
			failOn(t, err)
			if got := read(t, h); got != "monolith" {
				t.Errorf("topology = %q, want monolith", got)
			}
		})
	}
}

// The search for the topology walks the whole tree, so it has to stay within the
// time limit of the scan. This limit is over before either of them starts.
func TestCachedScan_TopologySharesTheTimeLimit(t *testing.T) {
	h := NewHandlerRegistry(testLogger())
	res, err := h.cachedScan(t.Context(), writeFivePackages(t), "", scanner.ScanOptions{Timeout: time.Nanosecond})
	if !errors.Is(err, scanner.ErrLimitReached) {
		t.Fatalf("want ErrLimitReached, got %v", err)
	}
	if res.Graph.Topology != model.TopologyUnknown {
		t.Errorf("topology = %q was found after the time was up", res.Graph.Topology)
	}
}

// A combined scan used to add the second repo to the cached graph of the first,
// so a later scan of the first repo alone returned both.
func TestArchScan_CombinedScanLeavesTheCachedOnesAlone(t *testing.T) {
	first, second := writeFivePackages(t), t.TempDir()
	writeTestFile(t, second, "go.mod", "module example.com/other\n\ngo 1.22\n")
	writeTestFile(t, second, "other/a.go", "package other\n")
	h := NewHandlerRegistry(testLogger())

	combined, err := h.archScan(t.Context(), ArchScanArgs{Paths: []string{first, second}})
	failOn(t, err)
	if combined.NodeCount != 6 || combined.Topology != "unknown" {
		t.Errorf("want 6 nodes and no single topology for two repos, got %d and %q", combined.NodeCount, combined.Topology)
	}
	alone, err := h.archScan(t.Context(), ArchScanArgs{Path: first})
	failOn(t, err)
	if alone.NodeCount != 5 {
		t.Errorf("the first repo has 5 packages, got %d nodes", alone.NodeCount)
	}
}
