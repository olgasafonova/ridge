# Changelog

All notable changes to ridge are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/). Before 1.0.0, a minor version can
change tool arguments or result fields.

## [Unreleased]

### Added

- `arch_generate` returns a `readback`: node and edge counts, the kept nodes
  with their neighbours, every dropped node with the option that dropped it
  (`view_level`, `prune_threshold` or `min_degree`), and the entry points with
  what they reach. The new `select` argument narrows it to named nodes. It is
  built from the graph, so a `max_chars` cut does not change it. Before, only
  nodes dropped by `prune_threshold` were named.
- The readback's edges match the drawn arrows: for the formats that leave out
  an arrow a longer path already implies (Mermaid, PlantUML, C4, Structurizr,
  draw.io, Excalidraw), the readback leaves it out too. A neighbour or reach
  list cut at 50 names now carries `in_total`, `out_total` or `reaches_total`
  with the full count.
- `arch_diff`, `arch_drift` and `arch_drift_explain` report `coverage`: files
  analyzed and failed on each side, truncation, and whether the two scans are
  directly comparable, with the reasons when they are not. A file that parsed
  on one side and failed on the other used to show up as removed or added
  components with nothing to say why. `arch_drift_explain` opens with the
  caveat, an empty diff included.
- `arch_snapshot` records its scan's coverage in the snapshot file. Snapshots
  written before this have none, and `arch_diff` reports them as
  "base scan coverage was not recorded".
- Scan stats count `files_failed` and list up to 50 `failed_files`; analyzer
  errors were logged and otherwise dropped.
- `arch_validate` reports `unchecked`: checks that could not run, which used
  to pass silently. That covers a `tsconfig.json` that does not parse or a
  `go.mod` that cannot be read, a custom rule whose `from` (or, for
  `no_dependency`, `to`) pattern matches no nodes, and an `.arch-rules.yaml`
  that failed to load or was ignored because the in-repo opt-in is unset. It
  also reports the scan's `coverage`, and the summary says when either one
  limits the result. `valid` keeps its meaning: it covers the checks that ran.
- `detector.Validate`, `CheckEnvironmentReport` and `CheckCustomRulesReport`
  return violations together with the unchecked entries.

### Changed

- `drift.Save` takes the scan's coverage as a fourth argument (nil allowed).
- `arch_history` leaves `changes_from_previous` out when the commit or the one
  before it was not scanned completely. Before, a commit that followed a failed
  one was compared with the last commit that did scan.

### Fixed

- Eight tools did not say when `max_files`, `max_nodes` or `timeout_secs` cut
  their scan short: `arch_dependencies`, `arch_blast_radius`, `arch_dataflow`,
  `arch_boundaries`, `arch_explain`, `arch_metrics`, `arch_recommend` and
  `arch_generate`. They now add a `scan_warning` and the scan's `coverage`. A
  complete scan returns what it did before. `arch_blast_radius` also says so
  when the target is not in the part that was scanned.
- `arch_history` showed 0 nodes for a commit whose scan stopped at a limit. It
  now keeps the counts of the scanned part and adds the scan's `coverage`. A
  commit that could not be checked out or scanned carries a `scan_error`, so
  neither looks like a commit without code.
- `arch_snapshot` says in its reply when the scan was cut, with the same
  `scan_warning` and `coverage`. The snapshot file already recorded it.
- `arch_recommend` called with a repo alias read the server's working directory
  to find service boundaries. It now reads the registered repo. The
  recommendations are the same, because none of them use the boundaries.
- A scan cut by a short `timeout_secs` was returned from the cache after
  `timeout_secs` was raised. The timeout is now part of the cache key.
- `arch_drift` and `arch_drift_explain` failed with "scan limit reached" when a
  limit cut one of the two scans. They now return the diff, marked as not
  directly comparable with the side that was cut.
- `arch_history`, `arch_snapshot`, `arch_generate` with `format=json`, the text
  of `arch_explain` and the scan info in the repo registry gave the topology as
  "unknown" unless `arch_scan` had just run on the same path. They now give the
  same topology as `arch_scan`.
- `arch_scan` searched for the topology without a time limit, so a short
  `timeout_secs` did not hold on a large tree. The search now shares
  `timeout_secs` with the scan. When the scan uses it up, the topology is
  "unknown".
- `arch_boundaries`, `arch_explain` and `arch_recommend` ignored `timeout_secs`
  while they searched for service boundaries. In the first two the search now
  runs beside the scan with the same limit. When it is cut, `scan_warning` says
  so and there is no topology verdict. `arch_recommend` no longer searches,
  because no recommendation uses the boundaries.
- `arch_validate` and `arch_recommend` ignored `timeout_secs` while they looked
  for `go.mod` and `tsconfig.json` files. In `arch_validate` that check now runs
  beside the scan with the same limit, and is listed in `unchecked` when it is
  cut. `arch_recommend` no longer runs it, because no recommendation uses it.
- A call that the client cancelled left its cut scan in the cache, so for 5
  minutes other calls on the same path could return a few nodes or none. With a
  repo alias it also overwrote the counts in the registry. A scan that the
  caller ended is no longer kept.
- `arch_scan` with `paths` added the other repos to the cached graph of the
  first one, so for 5 minutes a scan of the first repo alone returned them all.
- MCP calls with only a `repo` alias were refused in all 16 tools that take one,
  and so was `arch_scan` with only `paths`: the input schema required `path`. It
  is now optional. A call that names no codebase still fails, with "either path
  or repo is required".

## [0.1.0] - 14-11-2026

First tagged release. Until now `go install ...@latest` built whatever was on
`main`; it now resolves to this tag.

### Tools (19)

- **Analysis:** `arch_scan`, `arch_focus`, `arch_dependencies`,
  `arch_blast_radius`, `arch_dataflow`, `arch_boundaries`, `arch_explain`
- **Diagram:** `arch_generate`
- **Drift:** `arch_diff`, `arch_drift`, `arch_drift_explain`
- **Validation:** `arch_validate`, `arch_metrics`, `arch_recommend`
- **History:** `arch_history`
- **Export:** `arch_snapshot`
- **Registry:** `arch_registry_add`, `arch_registry_remove`, `arch_registry_list`

### Languages

- Go, through `go/ast`
- TypeScript, Python, Rust and Java, through tree-sitter
- Markdown: Obsidian wiki-links and relative `.md` links

### Output formats

Mermaid, PlantUML, C4, Structurizr DSL, JSON, draw.io, Excalidraw,
self-contained HTML, and a D3 force-directed graph (`forcegraph`).

### Highlights of the work leading up to this tag

- `arch_generate` caps the diagram at 100,000 characters by default. A
  longer one comes back with `truncated: true`, `total_chars`, and a note
  naming the `max_chars` that returns it whole (#77).
- `arch_generate` takes `group_depth` to collapse files into one box per
  folder, for module graphs too large to draw file by file (#71).
- Scan controls (`max_files`, `max_nodes`, `skip_dirs`, `skip_globs`,
  `include_tests`, `timeout_secs`, `workers`) on the scanning tools, including
  `arch_drift` and `arch_history` (#72, #73, #74).
- A `scan` subcommand runs one scan to JSON without an MCP client: `ridge scan <path>` after `go install`, `code-to-arch scan <path>` after `make build` (#72).
- Root-relative, stable node IDs for Go, Python, Rust, Java and TypeScript,
  so drift between two refs compares like with like (#69, #73, #74).
- TypeScript: real route extraction, SvelteKit and Svelte support, SvelteKit
  form actions (#71, #73, #76). Java: imports of project classes link to
  their modules (#75).
- `arch_validate` baseline write/check modes, so known violations can be
  ratcheted down instead of failing every run (#31).
- `arch_recommend` and `arch_boundaries` return graph-derived evidence and a
  confidence for each finding (#25, #28).
- Secret-shaped content is masked in sample snippets before it reaches a
  node's source (#29).
- `RIDGE_ALLOWED_DIRS` restricts which directories may be scanned.
- `tools/list` advertises a one-hour cache TTL (#46).

[Unreleased]: https://github.com/olgasafonova/ridge/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/olgasafonova/ridge/releases/tag/v0.1.0
