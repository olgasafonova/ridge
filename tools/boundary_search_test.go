package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// boundaryTools are the tools that search for service boundaries themselves.
var boundaryTools = []string{"arch_boundaries", "arch_explain"}

// timeIsUp returns a context whose deadline passed before the call.
func timeIsUp(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	t.Cleanup(cancel)
	return ctx
}

// saysSearchCut reports whether the warning names the search for boundaries.
func saysSearchCut(partial PartialScan) bool {
	return strings.Contains(partial.ScanWarning, "search for service boundaries stopped at timeout_secs")
}

// The search walks the whole tree, so it has to stop at the time limit too. The
// first call puts a complete scan in the cache. In the second call only the
// search can be cut, and the result has to say that.
func TestBoundaryTools_SayWhenOnlyTheSearchWasCut(t *testing.T) {
	dir := writeFivePackages(t)
	for _, name := range boundaryTools {
		t.Run(name, func(t *testing.T) {
			h := NewHandlerRegistry(testLogger())
			_, err := graphTools[name](t.Context(), h, dir, ScanControl{})
			failOn(t, err)

			res, err := graphTools[name](timeIsUp(t), h, dir, ScanControl{})
			failOn(t, err)
			got := partialScanFields(t, res)
			if !saysSearchCut(got) {
				t.Errorf("the result does not say that the search was cut: %+v", got)
			}
			if got.Coverage != nil {
				t.Errorf("the scan was complete, but the result has a coverage block: %+v", got.Coverage)
			}
		})
	}
}

// With no time at all, both parts are cut and the warning names both.
func TestBoundaryTools_SayWhenTheScanAndTheSearchWereCut(t *testing.T) {
	dir := writeFivePackages(t)
	for _, name := range boundaryTools {
		t.Run(name, func(t *testing.T) {
			res, err := graphTools[name](timeIsUp(t), NewHandlerRegistry(testLogger()), dir, ScanControl{})
			failOn(t, err)
			got := partialScanFields(t, res)
			if !saysSearchCut(got) || !strings.Contains(got.ScanWarning, scanLimitWarning) {
				t.Errorf("the warning does not name both the scan and the search: %q", got.ScanWarning)
			}
			if got.Coverage == nil {
				t.Error("the scan was cut, but the result has no coverage block")
			}
		})
	}
}

// Half a tree can point to the wrong topology, so a search that was cut gives
// no topology and no boundaries.
func TestArchBoundaries_NoVerdictFromASearchThatWasCut(t *testing.T) {
	args := ArchBoundariesArgs{Path: writeFivePackages(t)}
	res, err := NewHandlerRegistry(testLogger()).archBoundaries(timeIsUp(t), args)
	failOn(t, err)
	if res.Topology != "unknown" {
		t.Errorf("topology = %q was found after the time was up", res.Topology)
	}
	if !res.Ambiguous {
		t.Error("an unknown topology has to be marked ambiguous")
	}
	if len(res.Boundaries) != 0 {
		t.Errorf("want no boundaries, got %+v", res.Boundaries)
	}
	if res.Boundaries == nil {
		t.Error("boundaries is null in the JSON, want an empty list")
	}
	if !strings.Contains(res.Reason, "timeout_secs") {
		t.Errorf("reason does not name the limit: %q", res.Reason)
	}
}

func TestArchExplain_NoVerdictFromASearchThatWasCut(t *testing.T) {
	args := ArchExplainArgs{Path: writeFivePackages(t)}
	res, err := NewHandlerRegistry(testLogger()).archExplain(timeIsUp(t), args)
	failOn(t, err)
	if len(res.Evidence) == 0 || strings.Contains(res.Evidence[0], "Classified as") {
		t.Errorf("the topology was found after the time was up: %v", res.Evidence)
	}
}

// The caller sets no deadline here, so only the limit itself can stop the search.
func TestSearchBoundaries_StopsAtItsOwnLimit(t *testing.T) {
	h := NewHandlerRegistry(testLogger())
	found, err := h.searchBoundaries(t.Context(), writeFivePackages(t), time.Nanosecond)
	if !errors.Is(err, context.DeadlineExceeded) || found != nil {
		t.Errorf("want no boundaries and a passed deadline, got %+v and %v", found, err)
	}
}
