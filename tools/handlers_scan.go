package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/olgasafonova/ridge/internal/detector"
	"github.com/olgasafonova/ridge/internal/infra"
	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/registry"
	"github.com/olgasafonova/ridge/internal/safepath"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// =============================================================================
// Scan helpers
// =============================================================================

// cachedScan checks the cache before running a full scan.
// When alias is non-empty, loads/saves incremental scan state and updates registry metadata.
// Those writes are cache state under ~/.mcp-context/, not changes to the
// scanned code, which is why the scan tools stay readOnlyHint=true.
// Returns the result even on ErrLimitReached (partial result).
func (h *HandlerRegistry) cachedScan(ctx context.Context, path, alias string, opts scanner.ScanOptions) (*scanner.ScanResult, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = path
	}

	key := infra.CacheKey(absPath, scanOptsKey(opts))
	if cached, ok := h.cache.Get(key); ok {
		h.logger.Debug("Scan cache hit", "path", absPath)
		return cached, nil
	}

	if alias != "" {
		opts.State = h.loadIncrementalState(alias, absPath)
	}

	result, err := h.scanWithTopology(ctx, path, opts)
	if err != nil && !errors.Is(err, scanner.ErrLimitReached) {
		return nil, err
	}

	h.keepScan(ctx, key, alias, result)
	return result, err
}

// keepScan puts result in the cache and, for an alias, in the registry. ctx is
// the caller's. When it is done, the caller ended the scan, not a limit in the
// cache key, so nothing is kept.
func (h *HandlerRegistry) keepScan(ctx context.Context, key, alias string, result *scanner.ScanResult) {
	if ctx.Err() != nil {
		return
	}
	h.cache.Put(key, result)
	if alias != "" && result.State != nil {
		h.persistIncrementalState(alias, result)
	}
}

// scanWithTopology scans path and sets the topology of the graph, which the
// scanner itself leaves at unknown. The two share opts.Timeout, so the topology
// also stays unknown when the scan has used up the time.
// Returns the result even on ErrLimitReached, like the scanner.
func (h *HandlerRegistry) scanWithTopology(ctx context.Context, path string, opts scanner.ScanOptions) (*scanner.ScanResult, error) {
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	result, err := h.scanner.ScanWithOptions(ctx, path, opts)
	if err != nil && !errors.Is(err, scanner.ErrLimitReached) {
		return nil, err
	}
	if boundaries, boundaryErr := detector.DetectBoundariesContext(ctx, path); boundaryErr == nil {
		result.Graph.Topology = boundaries.Topology
	}
	return result, err
}

// scanOptsKey builds a deterministic cache-key suffix from the limit and
// skip-pattern fields of ScanOptions. The timeout is one of the limits: without
// it, a scan cut by a short timeout would also answer the call that raises it.
func scanOptsKey(opts scanner.ScanOptions) string {
	return fmt.Sprintf("%d|%d|%s|%d|%t|%s|%s",
		opts.MaxFiles, opts.MaxNodes, opts.Timeout, opts.Workers, opts.IncludeTests,
		strings.Join(opts.SkipDirs, ","),
		strings.Join(opts.SkipGlobs, ","),
	)
}

// loadIncrementalState reads persistent scan state for an alias, falling back
// to a fresh state when none exists or loading fails.
func (h *HandlerRegistry) loadIncrementalState(alias, absPath string) *scanner.ScanState {
	if h.repoRegistry == nil {
		return nil
	}
	statePath := h.repoRegistry.StatePath(registry.Alias(alias))
	state, loadErr := infra.LoadJSON[scanner.ScanState](statePath)
	if loadErr != nil {
		if !os.IsNotExist(loadErr) {
			h.logger.Warn("Failed to load scan state, starting fresh", "alias", alias, "error", loadErr)
		}
		return scanner.NewScanState(absPath)
	}
	return state
}

// persistIncrementalState writes the post-scan state and refreshes the registry
// row for the alias. Failures are logged but non-fatal.
func (h *HandlerRegistry) persistIncrementalState(alias string, result *scanner.ScanResult) {
	if h.repoRegistry == nil {
		return
	}
	statePath := h.repoRegistry.StatePath(registry.Alias(alias))
	if saveErr := infra.SaveJSON(statePath, result.State); saveErr != nil {
		h.logger.Warn("Failed to save scan state", "alias", alias, "error", saveErr)
	}
	h.repoRegistry.UpdateScanInfo(registry.Alias(alias), registry.ScanInfo{
		NodeCount: result.Graph.NodeCount(),
		EdgeCount: result.Graph.EdgeCount(),
		Topology:  string(result.Graph.Topology),
	})
	if saveErr := h.repoRegistry.Save(); saveErr != nil {
		h.logger.Warn("Failed to save registry", "error", saveErr)
	}
}

// scanPath runs a cached scan and unwraps the graph.
// Returns the graph even on ErrLimitReached; the PartialScan then says so, and
// callers embed it in their result.
func (h *HandlerRegistry) scanPath(ctx context.Context, path, alias string, sc ScanControl) (*model.ArchGraph, PartialScan, error) {
	result, err := h.cachedScan(ctx, path, alias, sc.toScanOptions())
	if err != nil && !errors.Is(err, scanner.ErrLimitReached) {
		return nil, PartialScan{}, err
	}
	return result.Graph, partialScan(result), nil
}

// =============================================================================
// arch_scan
// =============================================================================

// ArchScanArgs are the arguments for arch_scan.
type ArchScanArgs struct {
	Path           string   `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Paths          []string `json:"paths,omitempty" jsonschema:"Scan several codebase roots in one call and merge them into a single graph. Use instead of path for a multi-repo or monorepo view."`
	Repo           string   `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	Detail         string   `json:"detail,omitempty" jsonschema:"Response depth: summary (counts and topology only; the default) or full (also emits the node and edge lists)."`             // "summary" (default) or "full"
	Samples        bool     `json:"samples,omitempty" jsonschema:"Include a short source excerpt on each file-backed node, so the graph can be read without opening files. Off by default."` // when true, populate Node.Source with N source lines for file-backed nodes
	SampleLines    int      `json:"sample_lines,omitempty" jsonschema:"Lines of source to include per sample. Defaults to 6. Has no effect unless samples is true."`                         // lines per sample (default 6); requires samples=true
	MaxDetailNodes int      `json:"max_detail_nodes,omitempty" jsonschema:"Cap on nodes and edges emitted when detail is full. Defaults to 1000; exceeding it marks the result truncated."`  // cap on nodes/edges emitted when detail="full" (default 1000); results past the cap set truncated=true
	ScanControl
}

// ArchScanResult is the result of arch_scan.
type ArchScanResult struct {
	RootPath  string             `json:"root_path"`
	Topology  string             `json:"topology"`
	NodeCount int                `json:"node_count"`
	EdgeCount int                `json:"edge_count"`
	Nodes     []*model.Node      `json:"nodes,omitempty"`
	Edges     []*model.Edge      `json:"edges,omitempty"`
	Summary   string             `json:"summary"`
	Stats     *scanner.ScanStats `json:"stats,omitempty"`
	Truncated bool               `json:"truncated,omitempty"`
}

// Scan runs arch_scan outside an MCP session. The scan subcommand of the
// binary uses it, so both routes return the same result for the same args.
func (h *HandlerRegistry) Scan(ctx context.Context, args ArchScanArgs) (*ArchScanResult, error) {
	return h.archScan(ctx, args)
}

func (h *HandlerRegistry) archScan(ctx context.Context, args ArchScanArgs) (*ArchScanResult, error) {
	if err := validateScanInputs(args); err != nil {
		return nil, err
	}
	if len(args.Paths) > 0 {
		return h.archScanMulti(ctx, args)
	}
	return h.archScanSingle(ctx, args)
}

// validateScanInputs enforces the mutual exclusion between args.Paths and
// args.Path/args.Repo: a single arch_scan call must use one shape or the other.
func validateScanInputs(args ArchScanArgs) error {
	if len(args.Paths) == 0 {
		return nil
	}
	if args.Path != "" || args.Repo != "" {
		return fmt.Errorf("use either path or paths, not both")
	}
	return nil
}

func (h *HandlerRegistry) archScanSingle(ctx context.Context, args ArchScanArgs) (*ArchScanResult, error) {
	path, alias, err := h.resolveRepoPath(args.Path, args.Repo)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateScanPath(path); err != nil {
		return nil, err
	}

	result, err := h.cachedScan(ctx, path, alias, args.toScanOptions())
	if err != nil && !errors.Is(err, scanner.ErrLimitReached) {
		return nil, fmt.Errorf("scanning codebase: %w", err)
	}
	graph := result.Graph

	res := &ArchScanResult{
		RootPath:  graph.RootPath,
		Topology:  string(graph.Topology),
		NodeCount: graph.NodeCount(),
		EdgeCount: graph.EdgeCount(),
		Summary:   graph.Summary(),
		Stats:     &result.Stats,
		Truncated: result.Truncated,
	}

	if strings.EqualFold(args.Detail, "full") {
		if args.Samples {
			scanner.PopulateSamples(graph, args.SampleLines)
		}
		graph.RelativePaths()
		res.Nodes = graph.Nodes()
		res.Edges = graph.Edges()
		clipFullDetail(res, args.MaxDetailNodes)
	}

	return res, nil
}

// archScanMulti scans each path in args.Paths independently and merges results
// into a single graph. Each node carries a Source field recording which scan
// root produced it. The merged graph uses the first path as RootPath.
func (h *HandlerRegistry) archScanMulti(ctx context.Context, args ArchScanArgs) (*ArchScanResult, error) {
	if len(args.Paths) == 0 {
		return nil, fmt.Errorf("paths must not be empty")
	}

	merged, truncated, totalStats, err := h.scanAndMergePaths(ctx, args.Paths, args.toScanOptions())
	if err != nil {
		return nil, err
	}

	res := summaryResult(merged, &totalStats, truncated)
	if strings.EqualFold(args.Detail, "full") {
		populateFullDetail(res, merged, args.Samples, args.SampleLines)
		clipFullDetail(res, args.MaxDetailNodes)
	}
	return res, nil
}

// scanAndMergePaths runs cachedScan on each path and merges all resulting
// graphs into one. Returns the merged graph, whether any scan was truncated,
// and aggregated stats. The topology of the merged graph stays unknown: each
// path has its own.
func (h *HandlerRegistry) scanAndMergePaths(ctx context.Context, paths []string, opts scanner.ScanOptions) (*model.ArchGraph, bool, scanner.ScanStats, error) {
	var (
		merged     *model.ArchGraph
		truncated  bool
		totalStats scanner.ScanStats
	)
	for _, p := range paths {
		if err := safepath.ValidateScanPath(p); err != nil {
			return nil, false, scanner.ScanStats{}, fmt.Errorf("invalid path %q: %w", p, err)
		}
		result, err := h.cachedScan(ctx, p, "", opts)
		if err != nil && !errors.Is(err, scanner.ErrLimitReached) {
			return nil, false, scanner.ScanStats{}, fmt.Errorf("scanning %q: %w", p, err)
		}
		truncated = truncated || result.Truncated
		addScanStats(&totalStats, result.Stats)
		merged = mergeScanned(merged, result.Graph)
	}
	return merged, truncated, totalStats, nil
}

// summaryResult builds the minimal-detail ArchScanResult.
func summaryResult(merged *model.ArchGraph, totalStats *scanner.ScanStats, truncated bool) *ArchScanResult {
	return &ArchScanResult{
		RootPath:  merged.RootPath,
		Topology:  string(merged.Topology),
		NodeCount: merged.NodeCount(),
		EdgeCount: merged.EdgeCount(),
		Summary:   merged.Summary(),
		Stats:     totalStats,
		Truncated: truncated,
	}
}

// populateFullDetail attaches Nodes and Edges (and optional samples) to res
// for "full" detail responses.
func populateFullDetail(res *ArchScanResult, merged *model.ArchGraph, samples bool, sampleLines int) {
	if samples {
		scanner.PopulateSamples(merged, sampleLines)
	}
	res.Nodes = merged.Nodes()
	res.Edges = merged.Edges()
}

// maxFullDetailNodes bounds the node/edge slices emitted by arch_scan
// detail="full". A scan of a large repo produces an unbounded graph; emitting
// it whole blows the caller's context (HG-2 cost-lens). Callers can raise the
// bound via max_detail_nodes. This is an emit-side cap only — the scan, graph,
// cache keys and incremental state are left untouched, and NodeCount/EdgeCount
// still report the true totals.
const maxFullDetailNodes = 1000

// clipFullDetail bounds res.Nodes/res.Edges to limit (falling back to
// maxFullDetailNodes when limit <= 0), flagging Truncated when anything is
// dropped. Edges are capped independently of nodes; in a truncated full dump
// some edges may reference clipped nodes, which Truncated=true signals.
func clipFullDetail(res *ArchScanResult, limit int) {
	if limit <= 0 {
		limit = maxFullDetailNodes
	}
	if len(res.Nodes) > limit {
		res.Nodes = res.Nodes[:limit]
		res.Truncated = true
	}
	if len(res.Edges) > limit {
		res.Edges = res.Edges[:limit]
		res.Truncated = true
	}
}

// =============================================================================
// arch_focus
// =============================================================================

// ArchFocusArgs are the arguments for arch_focus.
type ArchFocusArgs struct {
	Path string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	ScanControl
}

func (h *HandlerRegistry) archFocus(ctx context.Context, args ArchFocusArgs) (*ArchScanResult, error) {
	return h.archScan(ctx, ArchScanArgs{Path: args.Path, Repo: args.Repo, ScanControl: args.ScanControl})
}

// addScanStats accumulates a partial ScanStats into a running total.
func addScanStats(total *scanner.ScanStats, partial scanner.ScanStats) {
	total.FilesAnalyzed += partial.FilesAnalyzed
	total.FilesSkipped += partial.FilesSkipped
	total.NodesFound += partial.NodesFound
	total.EdgesFound += partial.EdgesFound
	total.DurationMs += partial.DurationMs
}

// mergeScanned merges next into accumulator and returns the merged graph. When
// accumulator is nil it starts a new graph with the root path of next, because
// next belongs to the scan cache and must not take in the nodes of other paths.
func mergeScanned(accumulator, next *model.ArchGraph) *model.ArchGraph {
	if accumulator == nil {
		accumulator = model.NewGraph(next.RootPath)
	}
	accumulator.Merge(next)
	return accumulator
}
