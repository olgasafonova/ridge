# Ridge

## Project
Go MCP server that scans codebases, generates architecture diagrams, and detects when code drifts from documented architecture. Supports Go (go/ast), TypeScript / Python / Rust / Java (tree-sitter), and Markdown (regex-based wiki-link / relative-link extraction). Outputs Mermaid, PlantUML, C4, Structurizr DSL, JSON, draw.io XML, Excalidraw JSON, self-contained HTML, and a D3 force-directed graph (9 formats total).

## Architecture
- `cmd/ridge/main.go` - entry point with stdio transport
- `cmd/ridge/scan.go` - `code-to-arch scan <path>`: one scan to JSON on stdout or `-out file`, no MCP client
- `internal/model/` - ArchGraph, Node, Edge, Diff types (core data model)
- `internal/scanner/` - File walker, orchestrator, sample-snippet population (`samples.go`)
- `internal/analyzer/golang/` - Go AST-based analysis (import-based deps, stdlib HTTP endpoints, infra classification)
- `internal/analyzer/typescript/` - tree-sitter TypeScript analysis (import-based deps, Express/NestJS endpoints, infra classification)
- `internal/analyzer/python/` - tree-sitter Python analysis (import-based deps, Flask/FastAPI/Django endpoints, infra classification)
- `internal/analyzer/rust/` - tree-sitter Rust analysis (use-decl deps, actix/axum/rocket route attributes, infra classification, reqwest/hyper HTTP calls)
- `internal/analyzer/java/` - tree-sitter Java analysis (import deps, Spring/JAX-RS/Quarkus annotations, infra classification, RestTemplate/WebClient HTTP calls)
- `internal/analyzer/markdown/` - Markdown link extraction (Obsidian wiki-links `[[note]]`, relative `.md` links)
- `internal/detector/` - Boundary detection, topology inference, dataflow tracing, rule validation, recommendations, blast-radius
- `internal/render/` - Output renderers: Mermaid, PlantUML, C4, Structurizr, JSON, draw.io, Excalidraw, HTML, forcegraph (D3)
- `internal/drift/` - Drift detection: graph comparison (exact ID match), severity classification, reports, narrative explanations
- `internal/registry/` - Persistent repo registry (aliases, scan metadata, state paths)
- `internal/safepath/` - Filesystem path validation (Abs + EvalSymlinks + Rel containment)
- `internal/infra/` - Cache, persistent state (persist.go for ~/.mcp-context/)
- `tools/` - MCP tool definitions and handlers
- `tracing/` - OpenTelemetry setup

## Tool Categories
- **analysis** (7 tools): arch_scan, arch_focus, arch_dependencies, arch_blast_radius, arch_dataflow, arch_boundaries, arch_explain
- **diagram** (1 tool): arch_generate
- **drift** (3 tools): arch_diff, arch_drift, arch_drift_explain
- **validation** (3 tools): arch_validate, arch_metrics, arch_recommend
- **history** (1 tool): arch_history
- **export** (1 tool): arch_snapshot
- **registry** (3 tools): arch_registry_add, arch_registry_remove, arch_registry_list

Total: 19 tools.

## Key Patterns
- ArchGraph is the central model; all analyzers produce Nodes and Edges into the same graph
- Language analyzers implement the Analyzer interface with `Analyze(path) ([]*Node, []*Edge, error)`
- Scanner orchestrates: walk files -> detect changes (incremental) -> delegate to analyzer -> merge graphs
- Incremental scanning: ScanState tracks per-file mtime + content hash; unchanged files reuse cached analysis results
- State persists to ~/.mcp-context/ridge/ via infra.StateDir() convention
- Renderers implement `Render(graph *ArchGraph, opts RenderOptions) (string, error)`
- Drift detection uses exact node ID matching + edge key comparison (no fuzzy matching)
- "USE WHEN" description pattern for optimal LLM tool selection
- Registry aliases enable `repo` param on all tools; resolveRepoPath resolves alias to path
- Registry-based scans persist incremental ScanState to ~/.mcp-context/ridge/state/<alias>.json

## Build & Test
```bash
make build       # Build binary
make test        # Run tests with race detector
make check       # fmt-check + vet + test
```

## Adding New Language Analyzers
1. Create `internal/analyzer/<lang>/analyzer.go` implementing the Analyzer interface
2. Return its file extensions from `Extensions()` and add its constructor to `defaultAnalyzers()` in `tools/handlers.go`; the scanner builds its extension map from those
3. Add tests beside the analyzer in `internal/analyzer/<lang>/`; they write source snippets into `t.TempDir()`, there is no `testdata/` directory

## CodeScene

After changing code, run `code_health_review` on the changed files. If Code Health drops, fix the issues, run the review again, and use `code_health_score` to confirm the result. Before finishing, run `pre_commit_code_health_safeguard` and only stop when it passes.


<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:ca08a54f -->
## Beads Issue Tracker

This project uses **bd (beads)** for issue tracking. Run `bd prime` to see full workflow context and commands.

### Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work
bd close <id>         # Complete work
```

### Rules

- Use `bd` for ALL task tracking — do NOT use TodoWrite, TaskCreate, or markdown TODO lists
- Run `bd prime` for detailed command reference and session close protocol
- Use `bd remember` for persistent knowledge — do NOT use MEMORY.md files

## Session close

- Do not commit or push without the maintainer's go-ahead.
- Never run `bd dolt push` or `bd sync`.
- After changing beads: `bd export > .beads/issues.jsonl`, check that its line count equals the total in `bd stats`, and commit the JSONL when the maintainer says to commit.
- Leave stashes and branches alone unless the maintainer asks.
<!-- END BEADS INTEGRATION -->
