// Package tools provides MCP tool definitions and handlers for Code to Arch MCP.
package tools

// ToolSpec defines a tool's metadata for declarative registration.
//
// register() emits every annotation hint explicitly, so a field left at its
// zero value is sent as false rather than omitted (omitted would mean the MCP
// spec defaults: destructive=true, openWorld=true). Destructive is only sent
// for non-read-only tools; TestEmittedAnnotations pins the expected value for
// each of them, so a new writing tool cannot ship without a deliberate choice.
//
// ReadOnly marks tools that do not modify the user's environment. Several
// read-only tools still make incidental side writes that are not the tool's
// purpose: scans with repo=alias persist incremental scan state and refresh
// registry metadata under ~/.mcp-context/ridge/, and arch_drift /
// arch_drift_explain / arch_history check refs out into temporary git
// worktrees that are removed afterwards. These are cache and transient
// writes, so the tools stay readOnly.
type ToolSpec struct {
	Name        string
	Method      string
	Description string
	Title       string
	Category    string
	ReadOnly    bool
	Destructive bool // meaningful only when ReadOnly is false
	Idempotent  bool
	OpenWorld   bool // false for every current tool: local files and local git only
}

// AllTools defines the MCP tools for code-to-arch analysis. The expected
// count is asserted in definitions_test.go; keep that test in sync when
// adding or removing tools.
var AllTools = []ToolSpec{
	{
		Name:   "arch_scan",
		Method: "ArchScan",
		Title:  "Scan Codebase Architecture",
		Description: `Analyze a codebase directory and generate an architecture model.
USE WHEN the user wants to understand the overall architecture of a project,
discover services, dependencies, and infrastructure components.
Also works on markdown directories (Obsidian vaults, doc trees) — each note becomes a node, wiki-links [[note]] and relative .md links become dependency edges.
Returns a summary by default; set detail="full" for the node/edge graph (capped at 1000 nodes and 1000 edges to bound response size; raise via max_detail_nodes, and check truncated in the response to know when the graph was clipped).
Pair detail="full" with samples=true to populate each file-backed node's source field with a few representative code lines (default 6, override via sample_lines) — useful for agents that want code context without a separate file Read round-trip.
For a single service or subdirectory, use arch_focus instead.
Pass paths (array of strings) instead of path to scan multiple directories and merge into a single graph — each node carries a source field recording which scan root produced it. Use this for cross-substrate analysis (code + docs + vault in one graph). paths and path/repo are mutually exclusive; passing both returns a validation error.
WHY: Parses Go with go/ast, TypeScript / Python / Rust / Java with tree-sitter (Svelte components through their script blocks; SvelteKit routes from +server.ts and +page.server.ts file paths), markdown with link extraction. Detects dependencies from import statements only; dynamic loading, reflection, or runtime service discovery is invisible.
FAILS WHEN: directory path doesn't exist (check path and retry), directory contains no supported files (Go, TypeScript, Python, Rust, Java, or markdown).`,
		Category: "analysis",
		ReadOnly: true,
	},
	{
		Name:   "arch_focus",
		Method: "ArchFocus",
		Title:  "Focus on Subsystem",
		Description: `Analyze a specific subdirectory or service within a codebase.
USE WHEN the user wants to zoom into one service or module, not the entire project.
Pass a subdirectory path; returns the same format as arch_scan scoped to that subtree.
FAILS WHEN: subdirectory path doesn't exist (check path), no supported files in that subtree (Go, TypeScript, Python, Rust, Java, or markdown).`,
		Category: "analysis",
		ReadOnly: true,
	},
	{
		Name:   "arch_generate",
		Method: "ArchGenerate",
		Title:  "Generate Architecture Diagram",
		Description: `Generate a diagram from a scanned architecture in the specified format.
USE WHEN the user wants a visual representation of the architecture.
Supports Mermaid, PlantUML, C4, Structurizr DSL, draw.io, Excalidraw, JSON, HTML, and forcegraph output.
View levels: system (high-level), container (services + infra), component (all packages).
The HTML format produces a self-contained page with the Mermaid runtime embedded inline (~900 KB output, no network requests when opened). Use HTML for human-facing review and link sharing. For Go MCP servers, HTML defaults to the component view because the container view returns near-empty output (packages and endpoints, no service-type nodes); pass view_level=container explicitly to override.
The forcegraph format produces a self-contained D3-driven force-directed page (~290 KB output) with drag-to-rearrange, wheel zoom, pan. Use forcegraph for hub-spoke graphs (knowledge vaults, doc trees, dense dependency networks) where Mermaid's hierarchical layout produces a long horizontal stripe.
Optional theme_bg and theme_fg hex colors (e.g. "#ffffff", "#1e293b") derive a full Mermaid color palette from two colors. Works with Mermaid and HTML formats.
Set prune_threshold (0.0-1.0) to remove ubiquitous nodes like logging or fmt that clutter diagrams. A value of 0.5 removes nodes targeted by more than 50% of source nodes.
Set min_degree (integer >= 1) to drop nodes whose total in+out degree is below the threshold — useful for knowledge graphs / Obsidian vaults where Mermaid's hierarchical layout breaks down past ~50 nodes. min_degree=5 typically reduces a 300-note vault to its hubs.
Set group_depth (integer >= 1) to collapse files into one box per folder with the number of imports on each arrow. Use it when a module graph has more boxes than a diagram can show (a few hundred files); group_depth=2 or 3 usually gives a readable layered view.
Output is capped at 100000 characters by default. A longer diagram comes back cut with truncated=true, total_chars set to the full length, and a note naming the max_chars that returns it whole. HTML and forcegraph exceed the default, so pass max_chars=1000000 for those.
The result carries readback: kept and dropped nodes with the option that dropped each (view_level, prune_threshold or min_degree), the neighbours on each kept node's edges, and entry points with what they reach. It describes the whole diagram even when truncated. Pass select with node names to answer "is X in the diagram and what connects to it" without reading the diagram.
FAILS WHEN: no architecture data loaded (run arch_scan or arch_focus first), invalid format name (valid: mermaid, plantuml, c4, structurizr, drawio, excalidraw, json, html, forcegraph).`,
		Category: "diagram",
		ReadOnly: true,
	},
	{
		Name:   "arch_dependencies",
		Method: "ArchDependencies",
		Title:  "Map Dependencies",
		Description: `Map all dependencies: internal packages, external libraries, and infrastructure.
USE WHEN the user asks about what depends on what, import graphs, or external service dependencies.
Returns categorized dependency lists with import paths and detected infrastructure.
WHY: Detects dependencies from static import analysis only. Runtime dependencies, reflection-based injection, or dynamically loaded plugins are not captured.
FAILS WHEN: no architecture data loaded (run arch_scan or arch_focus first).`,
		Category: "analysis",
		ReadOnly: true,
	},
	{
		Name:   "arch_blast_radius",
		Method: "ArchBlastRadius",
		Title:  "Compute Blast Radius",
		Description: `Find every node that transitively depends on a target file or package: the set of components whose work would be affected if the target changed.
USE WHEN the user asks "if I change X, what else needs review?", "what depends on this?", or wants to understand the impact of a change before making it.
Complements arch_dependencies (what X depends on, downstream) by walking the reverse direction (what depends on X, upstream).
Target can be a node ID (e.g. "pkg:internal/scanner") or a path suffix; the suffix match wins if the exact ID is not found.
Returns dependents grouped by depth: depth 1 is direct importers, depth 2 importers-of-importers, and so on. BFS records the shortest path back to the target. Cycles are not double-traversed.
Default max_depth is 50; lower for shorter output, raise for very deep import graphs.
WHY: Walks resolved import edges in reverse. Suffix matching makes targets like "internal/scanner" work even when node IDs are prefixed.
FAILS WHEN: no architecture data loaded (run arch_scan or arch_focus first), target string matches no node (run arch_scan to see available IDs and paths).`,
		Category: "analysis",
		ReadOnly: true,
	},
	{
		Name:   "arch_dataflow",
		Method: "ArchDataflow",
		Title:  "Trace Data Flow",
		Description: `Trace how data flows through the system from input to storage.
USE WHEN the user asks about data paths, where data enters the system,
how it gets processed, and where it ends up.
Identifies HTTP endpoints, message producers/consumers, and data stores.
Returns structured process traces: entry-to-terminal chains with confidence scores and edge types, grouped by entry point. Each trace shows the full path from an endpoint through intermediate packages to a terminal node (database, queue, cache, or external API).
WHY: Detects endpoints from static route patterns: Go HandleFunc/Handle and router verb calls (net/http, chi, gin, echo, fiber, gorilla/mux), TypeScript Express-style router calls, NestJS decorators and SvelteKit route files, Python Flask/FastAPI decorators and Django urls.py, Rust route attributes (actix-web, rocket), Java Spring mapping annotations and JAX-RS/Quarkus @Path. Other frameworks (axum and warp routers, for example) and code-generated routes may not be detected.
FAILS WHEN: no architecture data loaded (run arch_scan or arch_focus first). Returns empty data paths if the codebase has no HTTP handlers, message producers, or data stores.`,
		Category: "analysis",
		ReadOnly: true,
	},
	{
		Name:   "arch_boundaries",
		Method: "ArchBoundaries",
		Title:  "Detect Service Boundaries",
		Description: `Identify service and module boundaries within a codebase.
USE WHEN the user wants to understand how the codebase is divided,
whether it's a monolith, monorepo, or microservices.
Detects boundaries from go.mod/package.json, cmd/ directories, Dockerfiles, and k8s manifests.
Returns "signals" (marker counts, workspace/orchestration flags, and deployable-unit count behind the verdict), "graph_signals" (scan-derived: cross-boundary edge count and shared-database node IDs), "reason" (which rule fired), and "ambiguous" (true when the topology is a borderline/fallback call) so the classification can be verified, not just trusted.
WHY: Infers boundaries from conventional markers. Projects without go.mod, package.json, Dockerfiles, or k8s manifests produce weaker boundary detection and may report "unknown" topology (flagged ambiguous). "graph_signals" is omitted when the code scan fails; marker evidence still returns. When timeout_secs cuts the search for boundaries, topology is "unknown", every signal is zero and scan_warning says so: raise timeout_secs before drawing a conclusion.
FAILS WHEN: the path does not exist or is outside the allowed scan roots.`,
		Category: "analysis",
		ReadOnly: true,
	},
	{
		Name:   "arch_diff",
		Method: "ArchDiff",
		Title:  "Compare Against Baseline",
		Description: `Compare current code architecture against a stored baseline snapshot.
USE WHEN the user wants to check if the code has drifted from the documented architecture.
For comparing two git refs (branches/tags) instead, use arch_drift.
Returns a diff report with added/removed/modified components and severity classification, plus coverage: what each side scanned and whether the two are directly comparable. When coverage.comparable is false, read coverage.reasons before trusting a removed component; a snapshot saved before coverage was recorded always reports this.
WHY: Uses exact node ID matching, not fuzzy. Renamed packages or services appear as separate "removed" and "added" entries, not as "modified."
FAILS WHEN: no baseline snapshot exists (run arch_snapshot first to create one), snapshot was saved for a different project directory.`,
		Category: "drift",
		ReadOnly: true,
	},
	{
		Name:   "arch_drift",
		Method: "ArchDrift",
		Title:  "Detect Drift Between Refs",
		Description: `Detect architectural drift between two git references (branches, tags, commits).
USE WHEN the user wants to compare architecture between git refs,
like "how has the architecture changed since v1.0?"
For comparing against a saved baseline snapshot, use arch_diff instead.
Scans both refs and reports differences, plus coverage: files analyzed and failed on each side, and whether the diff is directly comparable. A file that parses on one ref and fails on the other shows up as removed or added components, and so does code past the point where a scan stopped at a limit; coverage.reasons names both cases.
WHY: Checks out each ref independently, scans both, and diffs the resulting architecture graphs. Works with any valid git ref (branch name, tag, commit SHA).
FAILS WHEN: directory is not a git repository, specified git ref doesn't exist (check branch/tag names with git branch -a or git tag).`,
		Category: "drift",
		ReadOnly: true,
	},
	{
		Name:   "arch_drift_explain",
		Method: "ArchDriftExplain",
		Title:  "Explain Drift in Plain English",
		Description: `Produce a 2-5 sentence narrative summary of architectural drift between two git refs.
USE WHEN the user wants a shareable plain-English drift summary for a PR description, standup, or changelog,
like "summarize what changed between v1.0 and main" or "explain the drift from last release."
For the structured JSON diff alone, use arch_drift instead.
Returns both the narrative paragraph and the underlying drift report. When the two scans are not directly comparable, the narrative opens with that caveat and its reasons.
WHY: Templates the structured diff into prose grouped by node type, change kind, and severity. No LLM call; output is deterministic.
FAILS WHEN: directory is not a git repository, specified git ref doesn't exist.`,
		Category: "drift",
		ReadOnly: true,
	},
	{
		Name:   "arch_validate",
		Method: "ArchValidate",
		Title:  "Validate Architecture Rules",
		Description: `Check architecture against rules: circular dependencies, layering violations, boundary crossings, environment inconsistencies (go.mod replace targets and tsconfig baseUrl/paths that don't exist on disk).
USE WHEN the user asks "are there any architecture problems?" or wants to enforce constraints.
Returns a list of violations with severity and suggested fixes, plus unchecked (checks that could not run: a tsconfig.json or go.mod that would not parse or read, a custom rule whose from or to pattern matched no nodes, a .arch-rules.yaml that did not load, a search for config files that timeout_secs cut) and coverage (files the scan analyzed, failed on, or cut off at a limit).
Ratchet mode for legacy codebases: baseline="write" grandfathers current violations into .arch-known-violations.json (commit it); baseline="check" then fails only on NEW violations — valid reflects new_violations only, while violations always lists everything including grandfathered ones. Override the file location with baseline_file (must stay inside the scanned repo).
For numeric health scores (coupling, instability), use arch_metrics instead.
FAILS WHEN: no architecture data loaded (run arch_scan or arch_focus first), baseline="check" without a baseline file (run baseline="write" first). Returns empty violations list if no problems found in the checks that ran; read unchecked and coverage before calling the codebase clean.`,
		Category:    "validation",
		ReadOnly:    false, // baseline="write" saves a known-violations file
		Destructive: true,  // baseline="write" overwrites an existing known-violations file
		Idempotent:  true,
	},
	{
		Name:   "arch_history",
		Method: "ArchHistory",
		Title:  "Architecture Evolution",
		Description: `Show how architecture has evolved over git history.
USE WHEN the user asks "how has the architecture changed over time?" or wants to see growth patterns.
Samples key commits/tags and shows component counts, new services, removed services.
An entry whose scan stopped at a limit carries coverage, and its counts cover only the scanned part. An entry that could not be checked out or scanned carries scan_error. changes_from_previous is left out when the commit or the one before it was not scanned completely.
For comparing exactly two git refs, use arch_drift instead.
FAILS WHEN: directory is not a git repository. Produces minimal output if the repo has too few commits or tags to show meaningful evolution.`,
		Category: "history",
		ReadOnly: true,
	},
	{
		Name:   "arch_snapshot",
		Method: "ArchSnapshot",
		Title:  "Save Architecture Baseline",
		Description: `Save the current architecture as a baseline for future drift detection.
USE WHEN the user wants to establish a reference point, like "save this as our v2.0 architecture."
Writes a JSON snapshot file that arch_diff can compare against.
WARNING: Overwrites any existing snapshot for this project directory without confirmation.
Writes to <path>/architecture.snapshot.json by default; pass output_file to choose another location inside the scanned directory.
FAILS WHEN: no architecture data loaded (run arch_scan or arch_focus first), the output file is outside the scanned directory or its location is not writable.`,
		Category:    "export",
		ReadOnly:    false, // writes a snapshot file
		Destructive: true,  // overwrites an existing snapshot file
		Idempotent:  true,  // same args rewrite the same file
	},
	{
		Name:   "arch_metrics",
		Method: "ArchMetrics",
		Title:  "Architecture Fitness Metrics",
		Description: `Compute structural metrics: coupling, instability, dependency depth.
USE WHEN the user asks about code quality, technical debt, architectural health,
or wants numeric scores to track over time.
For rule violations (circular deps, layering), use arch_validate instead.
Returns per-component coupling and instability scores plus project-wide averages.
WHY: Instability = Ce/(Ca+Ce). High instability (near 1.0) means a component depends on many others but few depend on it. Low instability (near 0.0) means many components depend on it, making it hard to change safely.
FAILS WHEN: no architecture data loaded (run arch_scan or arch_focus first).`,
		Category: "validation",
		ReadOnly: true,
	},
	{
		Name:   "arch_explain",
		Method: "ArchExplain",
		Title:  "Explain Architecture",
		Description: `Explain architecture decisions with code evidence.
USE WHEN the user asks "why is it structured this way?" or "explain the architecture."
Uses the scanned graph plus code patterns to provide architectural rationale.
For actionable improvement suggestions, use arch_recommend instead.
FAILS WHEN: no architecture data loaded (run arch_scan or arch_focus first).`,
		Category: "analysis",
		ReadOnly: true,
	},
	{
		Name:   "arch_recommend",
		Method: "ArchRecommend",
		Title:  "Recommend Architecture Improvements",
		Description: `Analyze architecture and recommend specific improvements with priorities.
USE WHEN the user asks "how should I improve this?" or "what should the architecture look like?"
Combines validation, metrics, and pattern analysis to produce actionable recommendations.
Each recommendation carries "evidence" (the triggering metric readings — value + threshold + node, e.g. instability 0.82 vs 0.70) and a "confidence" grade (high/medium/low), so a caller can verify why it fired instead of trusting the prose rationale.
For just violations, use arch_validate. For just metrics, use arch_metrics.
FAILS WHEN: no architecture data loaded (run arch_scan or arch_focus first).`,
		Category: "validation",
		ReadOnly: true,
	},
	{
		Name:   "arch_registry_add",
		Method: "ArchRegistryAdd",
		Title:  "Register Repository",
		Description: `Register a codebase directory under a short alias for repeated use.
USE WHEN the user wants to avoid passing the full path every time, or wants persistent incremental scan state across sessions.
Pass the absolute path and an optional alias (defaults to the directory basename).
Aliases persist to ~/.mcp-context/ridge/registry.json.
FAILS WHEN: path doesn't exist or is not a directory, alias is already registered (pick a different alias).`,
		Category:    "registry",
		Destructive: false, // additive: refuses an alias that already exists
		Idempotent:  false, // a repeat call with the same alias fails
	},
	{
		Name:   "arch_registry_remove",
		Method: "ArchRegistryRemove",
		Title:  "Unregister Repository",
		Description: `Remove a previously registered repository by alias.
USE WHEN the user no longer needs an alias, or wants to re-register a path under a different name.
Also deletes any persisted incremental scan state for the alias.
FAILS WHEN: alias not found in registry.`,
		Category:    "registry",
		Destructive: true, // deletes the alias and its persisted scan state
		Idempotent:  true, // removing an alias twice leaves the same end state
	},
	{
		Name:   "arch_registry_list",
		Method: "ArchRegistryList",
		Title:  "List Registered Repositories",
		Description: `List all registered repositories with their aliases, paths, and last scan metadata.
USE WHEN the user asks "what repos are registered?" or wants to see available aliases.
Entries whose paths no longer exist on disk are marked stale.
Returns an empty list if no repos are registered.`,
		Category: "registry",
		ReadOnly: true,
	},
}
