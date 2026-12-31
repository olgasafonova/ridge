package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/olgasafonova/ridge/internal/detector"
	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/safepath"
)

// =============================================================================
// arch_dataflow
// =============================================================================

type ArchDataflowArgs struct {
	Path string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	ScanControl
}

type ArchDataflowResult struct {
	Endpoints []string             `json:"endpoints"`
	DataPaths []string             `json:"data_paths"`
	Traces    []model.ProcessTrace `json:"traces"`
	Summary   string               `json:"summary"`
	PartialScan
}

func (h *HandlerRegistry) archDataflow(ctx context.Context, args ArchDataflowArgs) (*ArchDataflowResult, error) {
	path, alias, err := h.resolveRepoPath(args.Path, args.Repo)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateScanPath(path); err != nil {
		return nil, err
	}

	graph, partial, err := h.scanPath(ctx, path, alias, args.ScanControl)
	if err != nil {
		return nil, fmt.Errorf("scanning codebase: %w", err)
	}

	endpoints := ensureSlice(collectEndpointNames(graph))
	dataPaths := ensureSlice(collectDataPaths(graph))
	traces := detector.ComputeTraces(graph)

	return &ArchDataflowResult{
		Endpoints:   endpoints,
		DataPaths:   dataPaths,
		Traces:      traces,
		Summary:     fmt.Sprintf("Found %d endpoints, %d data paths, %d process traces", len(endpoints), len(dataPaths), len(traces)),
		PartialScan: partial,
	}, nil
}

// collectEndpointNames returns the names of all endpoint nodes in the graph.
func collectEndpointNames(graph *model.ArchGraph) []string {
	nodes := graph.NodesByType(model.NodeEndpoint)
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.Name)
	}
	return out
}

// collectDataPaths returns formatted "source -> target (label)" strings for
// every dataflow or read/write edge in the graph.
func collectDataPaths(graph *model.ArchGraph) []string {
	var out []string
	for _, e := range graph.Edges() {
		if e.Type == model.EdgeDataFlow || e.Type == model.EdgeReadWrite {
			out = append(out, fmt.Sprintf("%s -> %s (%s)", e.Source, e.Target, e.Label))
		}
	}
	return out
}

// =============================================================================
// arch_boundaries
// =============================================================================

type ArchBoundariesArgs struct {
	Path string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	ScanControl
}

type BoundaryInfo struct {
	Name    string   `json:"name"`
	Path    string   `json:"path"`
	Type    string   `json:"type"`
	Markers []string `json:"markers"`
}

type ArchBoundariesResult struct {
	Topology     string                   `json:"topology"`
	Boundaries   []BoundaryInfo           `json:"boundaries"`
	Signals      detector.TopologySignals `json:"signals"`                 // filesystem-marker evidence behind the verdict
	GraphSignals *detector.GraphSignals   `json:"graph_signals,omitempty"` // scan-derived evidence (cross-boundary edges, shared DB); nil when the scan fails
	Reason       string                   `json:"reason"`                  // which rule produced the topology
	Ambiguous    bool                     `json:"ambiguous"`               // true when the verdict is borderline
	Summary      string                   `json:"summary"`
	PartialScan
}

func (h *HandlerRegistry) archBoundaries(ctx context.Context, args ArchBoundariesArgs) (*ArchBoundariesResult, error) {
	path, alias, err := h.resolveRepoPath(args.Path, args.Repo)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateScanPath(path); err != nil {
		return nil, err
	}

	found, err := h.scanAndSearch(ctx, path, alias, args.ScanControl)
	if err != nil {
		return nil, err
	}

	// Best-effort scan for graph-derived evidence. Boundary detection itself
	// is marker-based and must keep working when a scan cannot (unsupported
	// language mix, scan limits), so a scan failure degrades to nil signals
	// instead of failing the tool.
	if found.scanErr != nil {
		h.logger.Warn("arch_boundaries: scan for graph signals failed; returning marker evidence only",
			"path", path, "error", found.scanErr)
	}

	result := found.boundaries
	if result == nil {
		return unknownBoundaries(found.partial), nil
	}
	graphSignals := detector.ComputeGraphSignals(result.Boundaries, found.graph)
	boundaries := toBoundaryInfos(result.Boundaries)

	return &ArchBoundariesResult{
		Topology:     string(result.Topology),
		Boundaries:   boundaries,
		Signals:      result.Signals,
		GraphSignals: graphSignals,
		Reason:       result.Reason,
		Ambiguous:    result.Ambiguous,
		Summary:      boundariesSummary(result, len(boundaries), graphSignals),
		PartialScan:  found.partial,
	}, nil
}

// unknownBoundaries is the result when the search ran out of time. The signals
// stay at zero, because the counts from part of a tree would look like evidence.
func unknownBoundaries(partial PartialScan) *ArchBoundariesResult {
	return &ArchBoundariesResult{
		Topology:    string(model.TopologyUnknown),
		Boundaries:  []BoundaryInfo{},
		Reason:      searchCutReason,
		Ambiguous:   true,
		Summary:     "No topology: " + searchCutReason,
		PartialScan: partial,
	}
}

// toBoundaryInfos converts detector boundaries to their response shape.
// Returns an empty (non-nil) slice when there are no boundaries so the JSON
// field renders as [] rather than null.
func toBoundaryInfos(detected []detector.Boundary) []BoundaryInfo {
	boundaries := make([]BoundaryInfo, 0, len(detected))
	for _, b := range detected {
		boundaries = append(boundaries, BoundaryInfo{
			Name:    b.Name,
			Path:    b.Path,
			Type:    b.Type,
			Markers: b.Markers,
		})
	}
	return boundaries
}

// boundariesSummary renders the one-line human summary for a boundary verdict,
// appending graph-derived evidence when a scan produced it.
func boundariesSummary(result *detector.BoundaryResult, boundaryCount int, graphSignals *detector.GraphSignals) string {
	summary := fmt.Sprintf("Detected %s topology with %d boundaries (%s)",
		result.Topology, boundaryCount, result.Reason)
	summary += fmt.Sprintf("; %d deployable units", result.Signals.DeployableUnits)
	if graphSignals != nil {
		shared := "no shared database"
		if graphSignals.SharedDatabase {
			shared = fmt.Sprintf("shared database (%s)", strings.Join(graphSignals.SharedDatabaseIDs, ", "))
		}
		summary += fmt.Sprintf(", %d cross-boundary edges, %s", graphSignals.CrossBoundaryEdges, shared)
	}
	if result.Ambiguous {
		summary += " — verdict is borderline; check signals"
	}
	return summary
}
