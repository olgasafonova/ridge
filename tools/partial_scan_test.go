package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// graphTools calls each tool that computes its result from a scanned graph and
// embeds PartialScan.
var graphTools = map[string]func(context.Context, *HandlerRegistry, string, ScanControl) (any, error){
	"arch_dataflow": func(ctx context.Context, h *HandlerRegistry, dir string, sc ScanControl) (any, error) {
		return h.archDataflow(ctx, ArchDataflowArgs{Path: dir, ScanControl: sc})
	},
	"arch_boundaries": func(ctx context.Context, h *HandlerRegistry, dir string, sc ScanControl) (any, error) {
		return h.archBoundaries(ctx, ArchBoundariesArgs{Path: dir, ScanControl: sc})
	},
	"arch_dependencies": func(ctx context.Context, h *HandlerRegistry, dir string, sc ScanControl) (any, error) {
		return h.archDependencies(ctx, ArchDependenciesArgs{Path: dir, ScanControl: sc})
	},
	"arch_blast_radius": func(ctx context.Context, h *HandlerRegistry, dir string, sc ScanControl) (any, error) {
		return h.archBlastRadius(ctx, ArchBlastRadiusArgs{Path: dir, Target: "pkg0", ScanControl: sc})
	},
	"arch_metrics": func(ctx context.Context, h *HandlerRegistry, dir string, sc ScanControl) (any, error) {
		return h.archMetrics(ctx, ArchMetricsArgs{Path: dir, ScanControl: sc})
	},
	"arch_explain": func(ctx context.Context, h *HandlerRegistry, dir string, sc ScanControl) (any, error) {
		return h.archExplain(ctx, ArchExplainArgs{Path: dir, ScanControl: sc})
	},
	"arch_recommend": func(ctx context.Context, h *HandlerRegistry, dir string, sc ScanControl) (any, error) {
		return h.archRecommend(ctx, ArchRecommendArgs{Path: dir, ScanControl: sc})
	},
	"arch_generate": func(ctx context.Context, h *HandlerRegistry, dir string, sc ScanControl) (any, error) {
		return h.archGenerate(ctx, ArchGenerateArgs{Path: dir, ScanControl: sc})
	},
	"arch_snapshot": func(ctx context.Context, h *HandlerRegistry, dir string, sc ScanControl) (any, error) {
		return h.archSnapshot(ctx, ArchSnapshotArgs{Path: dir, ScanControl: sc})
	},
}

// writeFivePackages writes a module with the packages pkg0 to pkg4.
func writeFivePackages(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeTestFile(t, dir, "go.mod", "module example.com/app\n\ngo 1.22\n")
	for i := range 5 {
		writeTestFile(t, dir, fmt.Sprintf("pkg%d/a.go", i), fmt.Sprintf("package pkg%d\n\nfunc F() {}\n", i))
	}
	return dir
}

// partialScanFields returns what a client reads: the two PartialScan fields
// from the JSON of a tool result.
func partialScanFields(t *testing.T, result any) PartialScan {
	t.Helper()
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var got PartialScan
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// saysCut reports whether both fields tell the client that the scan was cut.
func saysCut(partial PartialScan) bool {
	if partial.Coverage == nil {
		return false
	}
	return partial.Coverage.Truncated && partial.ScanWarning == scanLimitWarning
}

// TestGraphTools_SayWhenTheScanWasCut covers a fresh scan and a cached one,
// because a cached scan returns no ErrLimitReached.
func TestGraphTools_SayWhenTheScanWasCut(t *testing.T) {
	dir := writeFivePackages(t)
	for name, call := range graphTools {
		t.Run(name, func(t *testing.T) {
			h := NewHandlerRegistry(testLogger())
			for _, scan := range []string{"fresh", "cached"} {
				res, err := call(t.Context(), h, dir, ScanControl{MaxFiles: 2})
				if err != nil {
					t.Fatalf("%s scan: %v", scan, err)
				}
				if got := partialScanFields(t, res); !saysCut(got) {
					t.Errorf("%s scan: the result does not say it was cut: %+v", scan, got)
				}
			}
		})
	}
}

func TestGraphTools_SayNothingAboutACompleteScan(t *testing.T) {
	dir := writeFivePackages(t)
	for name, call := range graphTools {
		t.Run(name, func(t *testing.T) {
			res, err := call(t.Context(), NewHandlerRegistry(testLogger()), dir, ScanControl{})
			if err != nil {
				t.Fatal(err)
			}
			if got := partialScanFields(t, res); got != (PartialScan{}) {
				t.Errorf("complete scan reported as partial: %+v", got)
			}
		})
	}
}

// TestArchBlastRadius_TargetPastTheLimit checks that a target the scan never
// reached is not reported as simply missing.
func TestArchBlastRadius_TargetPastTheLimit(t *testing.T) {
	args := ArchBlastRadiusArgs{Path: writeFivePackages(t), Target: "pkg4", ScanControl: ScanControl{MaxFiles: 2}}
	_, err := NewHandlerRegistry(testLogger()).archBlastRadius(t.Context(), args)
	if err == nil || !strings.Contains(err.Error(), scanLimitWarning) {
		t.Errorf("want an error that names the scan limit, got %v", err)
	}
}
