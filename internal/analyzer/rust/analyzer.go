// Package rust provides Rust analysis using tree-sitter.
// Detects use-declarations, HTTP endpoints (actix-web, axum, rocket, warp),
// database/queue/cache infrastructure, and outbound HTTP client calls.
package rust

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/rust"

	"github.com/olgasafonova/ridge/internal/analyzer/common"
	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// Analyzer implements the scanner.Analyzer interface for Rust files.
type Analyzer struct {
	parser *sitter.Parser
}

// New creates a Rust analyzer with a tree-sitter parser.
func New() *Analyzer {
	p := sitter.NewParser()
	p.SetLanguage(rust.GetLanguage())
	return &Analyzer{parser: p}
}

// Extensions returns Rust file extensions.
func (a *Analyzer) Extensions() []string {
	return []string{".rs"}
}

// Language returns "rust".
func (a *Analyzer) Language() string {
	return "rust"
}

// Clone returns an independent copy with a fresh tree-sitter parser.
// Tree-sitter parsers are not thread-safe; each goroutine needs its own.
func (a *Analyzer) Clone() scanner.Analyzer {
	return New()
}

// rustAnalyzerVersion is the cache-invalidation key for this analyzer. Bump it
// when emitted Nodes/Edges change shape or when detector logic changes.
const rustAnalyzerVersion = "rust-v3"

// Signature returns the analyzer's behavior version used for cache invalidation.
func (a *Analyzer) Signature() string {
	return rustAnalyzerVersion
}

// maxFileBytes caps source size before parsing. Files past the cap return a
// module stub with skipped=size, matching the other tree-sitter analyzers.
const maxFileBytes = 5 * 1024 * 1024 // 5 MB

// Analyze parses a Rust file with no scan root. Module and endpoint IDs fall
// back to the parent-folder and bare-file-name forms; the scanner uses
// AnalyzeRooted instead.
func (a *Analyzer) Analyze(path string) ([]*model.Node, []*model.Edge, error) {
	return a.AnalyzeRooted("", path)
}

// AnalyzeRooted parses a Rust file and extracts architectural elements. With
// a scan root, module and endpoint IDs are built from the root-relative path,
// so every file gets its own nodes.
func (a *Analyzer) AnalyzeRooted(scanRoot, path string) ([]*model.Node, []*model.Edge, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("stat %s: %w", path, err)
	}
	file := common.SourceFile{Root: scanRoot, Path: path}
	if info.Size() > maxFileBytes {
		return []*model.Node{moduleSkippedForSize(file, info)}, nil, nil
	}

	src, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s: %w", path, err)
	}

	tree, err := a.parser.ParseCtx(context.Background(), nil, src)
	if err != nil {
		return nil, nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	defer tree.Close()
	root := tree.RootNode()

	rf := rustFile{src: source(src), modID: file.ModuleID(), file: file}
	uses := rf.src.imports(root)
	rf.framework = uses.framework()

	nodes := []*model.Node{{
		ID:       rf.modID,
		Name:     file.ModuleName(),
		Type:     model.NodeModule,
		Language: "rust",
		Path:     filepath.Dir(path),
	}}
	var edges []*model.Edge

	importNodes, importEdges := rf.importGraph(uses)
	nodes = append(nodes, importNodes...)
	edges = append(edges, importEdges...)

	routeNodes, routeEdges := rf.extractRoutes(root)
	nodes = append(nodes, routeNodes...)
	edges = append(edges, routeEdges...)

	callNodes, callEdges := rf.extractHTTPCalls(root)
	nodes = append(nodes, callNodes...)
	edges = append(edges, callEdges...)

	return nodes, edges, nil
}

// source is a parsed file's bytes; tree-sitter nodes index into it.
type source []byte

// text returns the source text a node spans.
func (s source) text(n *sitter.Node) string {
	return n.Content(s)
}

// rustFile is one parsed Rust file: its source, module ID, location, and the
// HTTP framework its use-declarations name.
type rustFile struct {
	src       source
	modID     string
	file      common.SourceFile
	framework string
}

// imports is the module paths a file's top-level use-declarations import, in
// source order, empty paths left out.
type imports []string

// imports collects the paths of every top-level use-declaration.
func (s source) imports(root *sitter.Node) imports {
	var paths imports
	for i := 0; i < int(root.ChildCount()); i++ {
		child := root.Child(i)
		if child.Type() != "use_declaration" {
			continue
		}
		if arg := child.ChildByFieldName("argument"); arg != nil {
			paths = append(paths, s.usePaths(arg)...)
		}
	}
	return slices.DeleteFunc(paths, func(p string) bool { return p == "" })
}

// importGraph emits a dependency edge per import plus any infra
// classification matches.
func (f rustFile) importGraph(uses imports) ([]*model.Node, []*model.Edge) {
	var nodes []*model.Node
	var edges []*model.Edge
	for _, importPath := range uses {
		edges = append(edges, &model.Edge{
			Source:     f.modID,
			Target:     "import:" + importPath,
			Type:       model.EdgeDependency,
			Label:      importPath,
			Confidence: 0.9,
		})
		infraNodes, infraEdges := common.ClassifyImport(importPath, f.modID, infraPatterns, "::")
		nodes = append(nodes, infraNodes...)
		edges = append(edges, infraEdges...)
	}
	return nodes, edges
}

// usePaths returns the colon-colon-separated module paths a use-declaration's
// argument imports.
//
//	use foo;                  → "foo"
//	use foo::bar::Baz;        → "foo::bar"    (strip the imported name)
//	use foo::bar::{Baz, Qux}; → "foo::bar"    (group imports already stop at the prefix)
//	use foo::{a, b};          → "foo"
//	use {a::X, b};            → "a", "b"      (a top-level list imports each item)
//	use foo::Bar as B;        → "foo"         (an alias imports its path)
//	use foo::bar::*;          → "foo::bar"    (a glob imports the module it opens)
func (s source) usePaths(arg *sitter.Node) []string {
	switch arg.Type() {
	case "identifier":
		return []string{s.text(arg)}
	case "scoped_identifier":
		return []string{s.withoutLastSegment(arg)}
	case "scoped_use_list":
		return []string{s.groupedUsePrefix(arg)}
	case "use_as_clause", "use_wildcard":
		return s.innerPaths(arg)
	case "use_list":
		var paths []string
		for i := 0; i < int(arg.NamedChildCount()); i++ {
			paths = append(paths, s.usePaths(arg.NamedChild(i))...)
		}
		return paths
	}
	return nil
}

// innerPaths returns the path an alias (`path as alias`) or a glob
// (`path::*`) wraps. A glob's path is the module itself, so it keeps its last
// segment.
func (s source) innerPaths(wrapper *sitter.Node) []string {
	if path := wrapper.ChildByFieldName("path"); path != nil {
		return s.usePaths(path)
	}
	if wrapper.NamedChildCount() == 0 {
		return nil
	}
	return []string{strings.TrimSpace(s.text(wrapper.NamedChild(0)))}
}

// withoutLastSegment returns a scoped path without its trailing `::Segment`.
// "foo::bar::Baz" → "foo::bar"; "foo" → "foo".
func (s source) withoutLastSegment(scoped *sitter.Node) string {
	path := strings.TrimSpace(s.text(scoped))
	if idx := strings.LastIndex(path, "::"); idx != -1 {
		return path[:idx]
	}
	return path
}

// groupedUsePrefix extracts the path prefix of a scoped_use_list node, which
// wraps shapes like `foo::bar::{Baz, Qux}`. Tree-sitter exposes the prefix as
// the `path` child field; when present we use it directly.
func (s source) groupedUsePrefix(node *sitter.Node) string {
	if p := node.ChildByFieldName("path"); p != nil {
		return strings.TrimSpace(s.text(p))
	}
	return s.beforeBraceGroup(node)
}

// beforeBraceGroup returns a node's text without a trailing `{...}` and any
// leftover `::` separator.
func (s source) beforeBraceGroup(node *sitter.Node) string {
	raw := s.text(node)
	if brace := strings.Index(raw, "{"); brace != -1 {
		raw = raw[:brace]
	}
	return strings.TrimSuffix(strings.TrimSpace(raw), "::")
}

// infraPatterns defines Rust crate prefixes for infrastructure detection.
var infraPatterns = []common.InfraPattern{
	{
		Packages: []string{"sqlx", "diesel", "mongodb", "postgres", "tokio_postgres", "mysql", "rusqlite", "sea_orm", "sled"},
		NodeType: model.NodeDatabase,
		EdgeType: model.EdgeReadWrite,
		NodeID:   "infra:database",
		NodeName: "Database",
	},
	{
		Packages: []string{"lapin", "rdkafka", "nats", "rumqttc", "amiquip"},
		NodeType: model.NodeQueue,
		EdgeType: model.EdgePublish,
		NodeID:   "infra:queue",
		NodeName: "Message Queue",
	},
	{
		Packages: []string{"redis", "memcache", "moka", "cached"},
		NodeType: model.NodeCache,
		EdgeType: model.EdgeReadWrite,
		NodeID:   "infra:cache",
		NodeName: "Cache",
	},
	{
		Packages: []string{"reqwest", "hyper", "isahc", "ureq", "surf"},
		NodeType: model.NodeExternalAPI,
		EdgeType: model.EdgeAPICall,
		NodeID:   "infra:external_api",
		NodeName: "External API",
	},
}

// framework names the HTTP framework the first framework import belongs to.
func (im imports) framework() string {
	for _, importPath := range im {
		switch {
		case strings.HasPrefix(importPath, "actix_web"):
			return "actix-web"
		case strings.HasPrefix(importPath, "axum"):
			return "axum"
		case strings.HasPrefix(importPath, "rocket"):
			return "rocket"
		case strings.HasPrefix(importPath, "warp"):
			return "warp"
		}
	}
	return "unknown"
}

// httpRouteMacros are the route-defining attribute macros recognized in
// actix-web and rocket: `#[get("/path")]`, `#[post("/path")]`, etc.
var httpRouteMacros = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "delete": "DELETE",
	"patch": "PATCH", "head": "HEAD", "options": "OPTIONS",
}

// extractRoutes finds attribute-based route definitions like `#[get("/users")]`.
// Reads the macro name (get/post/...) and the first string literal as the path.
func (f rustFile) extractRoutes(root *sitter.Node) ([]*model.Node, []*model.Edge) {
	var nodes []*model.Node
	var edges []*model.Edge

	common.WalkTree(root, func(node *sitter.Node) {
		if node.Type() != "attribute_item" {
			return
		}
		macro, path, ok := f.src.routeAttribute(node)
		if !ok {
			return
		}
		line := int(node.StartPoint().Row) + 1
		endpointID := f.file.EndpointID(line)
		nodes = append(nodes, &model.Node{
			ID:       endpointID,
			Name:     fmt.Sprintf("%s %s", macro, path),
			Type:     model.NodeEndpoint,
			Language: "rust",
			Path:     f.file.Path,
			Properties: map[string]string{
				"method":    macro,
				"route":     path,
				"line":      fmt.Sprintf("%d", line),
				"framework": f.framework,
			},
		})
		edges = append(edges, &model.Edge{
			Source:     f.modID,
			Target:     endpointID,
			Type:       model.EdgeAPICall,
			Label:      "serves",
			Confidence: 0.85,
		})
	})

	return nodes, edges
}

// routeAttribute recognizes a `#[get("/path")]`-shaped attribute_item and
// returns the method label and path string. Looks inside `attribute` →
// `identifier` (the macro name) plus `token_tree` (the args).
func (s source) routeAttribute(attr *sitter.Node) (method, path string, ok bool) {
	inner := findChildByType(attr, "attribute")
	if inner == nil {
		return "", "", false
	}
	macroName := ""
	if ident := findChildByType(inner, "identifier"); ident != nil {
		macroName = strings.ToLower(s.text(ident))
	}
	verb, found := httpRouteMacros[macroName]
	if !found {
		return "", "", false
	}
	tokens := findChildByType(inner, "token_tree")
	if tokens == nil {
		return "", "", false
	}
	pathStr := s.firstStringLiteral(tokens)
	if pathStr == "" {
		return "", "", false
	}
	return verb, pathStr, true
}

// findChildByType returns the first direct child with the given type, or nil.
func findChildByType(node *sitter.Node, typ string) *sitter.Node {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == typ {
			return child
		}
	}
	return nil
}

// firstStringLiteral walks the subtree and returns the first string literal's
// content with the quotes stripped.
func (s source) firstStringLiteral(node *sitter.Node) string {
	var found string
	common.WalkTree(node, func(n *sitter.Node) {
		if found != "" {
			return
		}
		if n.Type() != "string_literal" {
			return
		}
		found = strings.Trim(s.text(n), "\"")
	})
	return found
}

// httpClientObjects are the leading identifiers that hint at an outbound HTTP
// call. The grammar lets us match `reqwest::get("...")`, `Client::new()`, etc.
var httpClientObjects = map[string]bool{
	"reqwest": true, "hyper": true, "ureq": true, "isahc": true,
}

// extractHTTPCalls detects outbound HTTP client calls of the shape
// `reqwest::get("https://...")` (function path with a string-literal URL).
func (f rustFile) extractHTTPCalls(root *sitter.Node) ([]*model.Node, []*model.Edge) {
	var nodes []*model.Node
	var edges []*model.Edge

	common.WalkTree(root, func(node *sitter.Node) {
		host, method, rawURL, ok := f.src.httpClientCall(node)
		if !ok {
			return
		}
		serviceID := "service:" + host
		nodes = append(nodes, &model.Node{
			ID:   serviceID,
			Name: host,
			Type: model.NodeExternalAPI,
			Properties: map[string]string{
				"detected_via": "http_call",
			},
		})
		edges = append(edges, &model.Edge{
			Source:     f.modID,
			Target:     serviceID,
			Type:       model.EdgeAPICall,
			Label:      method + " " + rawURL,
			Confidence: 0.7,
			Properties: map[string]string{
				"url":  rawURL,
				"line": fmt.Sprintf("%d", int(node.StartPoint().Row)+1),
			},
		})
	})

	return nodes, edges
}

// httpClientCallSyntax holds the parsed shape of `<crate>::<verb>(<args>)`
// where crate is a known HTTP client crate and verb is an HTTP method name.
type httpClientCallSyntax struct {
	args *sitter.Node
	verb string
}

// httpClientCallSyntax recognizes a call_expression as an HTTP client call
// and returns the verb plus arguments node, or ok=false.
func (s source) httpClientCallSyntax(node *sitter.Node) (httpClientCallSyntax, bool) {
	if node.Type() != "call_expression" {
		return httpClientCallSyntax{}, false
	}
	fn := node.ChildByFieldName("function")
	if fn == nil || fn.Type() != "scoped_identifier" {
		return httpClientCallSyntax{}, false
	}
	parts := strings.Split(s.text(fn), "::")
	if len(parts) < 2 {
		return httpClientCallSyntax{}, false
	}
	verb := strings.ToLower(parts[len(parts)-1])
	if _, isVerb := httpRouteMacros[verb]; !isVerb || !httpClientObjects[parts[0]] {
		return httpClientCallSyntax{}, false
	}
	args := node.ChildByFieldName("arguments")
	if args == nil {
		return httpClientCallSyntax{}, false
	}
	return httpClientCallSyntax{args: args, verb: verb}, true
}

// httpClientCall recognizes `<crate>::<method>(<url-literal>)` shaped
// call_expression nodes and returns (host, method, rawURL) on a match.
func (s source) httpClientCall(node *sitter.Node) (host, method, rawURL string, ok bool) {
	syntax, syntaxOK := s.httpClientCallSyntax(node)
	if !syntaxOK {
		return "", "", "", false
	}
	rawURL = s.firstStringLiteral(syntax.args)
	if rawURL == "" {
		return "", "", "", false
	}
	h, hostOK := common.ParseServiceFromURL(rawURL)
	if !hostOK {
		return "", "", "", false
	}
	return h, strings.ToUpper(syntax.verb), rawURL, true
}

// moduleSkippedForSize builds a module node for a Rust file past the size cap.
func moduleSkippedForSize(file common.SourceFile, info os.FileInfo) *model.Node {
	return &model.Node{
		ID:       file.ModuleID(),
		Name:     file.ModuleName(),
		Type:     model.NodeModule,
		Language: "rust",
		Path:     filepath.Dir(file.Path),
		Properties: map[string]string{
			"skipped":    "size",
			"size_bytes": fmt.Sprintf("%d", info.Size()),
		},
	}
}
