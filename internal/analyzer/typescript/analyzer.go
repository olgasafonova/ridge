// Package typescript provides TypeScript/TSX analysis using tree-sitter.
// Detects imports, HTTP endpoints, database connections, and messaging patterns.
package typescript

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/typescript/tsx"
	"github.com/smacker/go-tree-sitter/typescript/typescript"

	"github.com/olgasafonova/ridge/internal/analyzer/common"
	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// Analyzer implements the scanner.Analyzer interface for TypeScript/TSX files.
type Analyzer struct {
	tsParser  *sitter.Parser
	tsxParser *sitter.Parser
	aliases   *aliasCache
}

// New creates a TypeScript analyzer with tree-sitter parsers.
func New() *Analyzer {
	tsParser := sitter.NewParser()
	tsParser.SetLanguage(typescript.GetLanguage())

	tsxParser := sitter.NewParser()
	tsxParser.SetLanguage(tsx.GetLanguage())

	return &Analyzer{
		tsParser:  tsParser,
		tsxParser: tsxParser,
		aliases:   newAliasCache(),
	}
}

// Extensions returns the file extensions this analyzer handles. Svelte
// components are read through their <script> blocks only.
func (a *Analyzer) Extensions() []string {
	return []string{".ts", ".tsx", svelteExt}
}

// Language returns "typescript".
func (a *Analyzer) Language() string {
	return "typescript"
}

// Clone returns an independent copy with fresh tree-sitter parsers.
// Tree-sitter parsers are not thread-safe; each goroutine needs its own.
func (a *Analyzer) Clone() scanner.Analyzer {
	return New()
}

// tsAnalyzerVersion is the cache-invalidation key for this analyzer. Bump it
// when emitted Nodes/Edges change shape or when detector logic changes
// (added/removed framework, new infra classification, schema migrations).
const tsAnalyzerVersion = "ts-v6"

// Signature returns the analyzer's behavior version used for cache invalidation.
func (a *Analyzer) Signature() string {
	return tsAnalyzerVersion
}

// maxFileBytes caps source size before parsing. Files past the cap return a
// module stub with skipped=size, matching the markdown analyzer convention.
// Bounds memory and parser work even with WalkTree's iterative walk.
const maxFileBytes = 5 * 1024 * 1024 // 5 MB

// Analyze parses a TypeScript file with no scan root. Module IDs fall back to
// the parent-folder form and relative imports stay unresolved; the scanner
// uses AnalyzeRooted instead.
func (a *Analyzer) Analyze(path string) ([]*model.Node, []*model.Edge, error) {
	return a.AnalyzeRooted("", path)
}

// AnalyzeRooted parses a TypeScript file and extracts architectural elements.
// With a scan root, the module ID is the root-relative path (unique per file)
// and relative imports are resolved to the module they point at.
func (a *Analyzer) AnalyzeRooted(scanRoot, path string) ([]*model.Node, []*model.Edge, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("stat %s: %w", path, err)
	}
	if info.Size() > maxFileBytes {
		return []*model.Node{moduleSkippedForSize(scanRoot, path, info.Size())}, nil, nil
	}

	src, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s: %w", path, err)
	}

	var markupEdges []*model.Edge
	if filepath.Ext(path) == svelteExt {
		markupEdges = svelteFormActionEdges(src, scanFile{root: scanRoot, path: path}.id())
		src = svelteScriptSource(src)
	}
	tree, err := a.parserFor(path).ParseCtx(context.Background(), nil, src)
	if err != nil {
		return nil, nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	defer tree.Close()
	root := tree.RootNode()

	file := scanFile{root: scanRoot, path: path}
	modID := file.id()

	nodes := []*model.Node{{
		ID:       modID,
		Name:     file.name(),
		Type:     model.NodeModule,
		Language: languageOf(path),
		Path:     filepath.Dir(path),
	}}
	edges := markupEdges

	importNodes, importEdges := extractImports(root, src, a.importerFor(file))
	nodes = append(nodes, importNodes...)
	edges = append(edges, importEdges...)

	ctx := fileCtx{
		src:      src,
		modID:    modID,
		scanRoot: scanRoot,
		filePath: path,
		// Detect framework from imports before extracting routes
		framework: detectFramework(root, src),
	}

	extractors := []func(*sitter.Node, fileCtx) ([]*model.Node, []*model.Edge){
		extractRoutes,
		extractSvelteKitRoutes,
		extractHTTPCalls,
	}
	if ctx.framework == "nestjs" {
		extractors = append(extractors, extractNestJSRoutes)
	}
	for _, extract := range extractors {
		n, e := extract(root, ctx)
		nodes = append(nodes, n...)
		edges = append(edges, e...)
	}

	return nodes, edges, nil
}

// parserFor picks the grammar for the file at path. Svelte script blocks and
// plain TypeScript share one; only .tsx needs the JSX-aware grammar.
func (a *Analyzer) parserFor(path string) *sitter.Parser {
	if filepath.Ext(path) == ".tsx" {
		return a.tsxParser
	}
	return a.tsParser
}

// languageOf names the source language of the file at path for node metadata.
func languageOf(path string) string {
	if filepath.Ext(path) == svelteExt {
		return "svelte"
	}
	return "typescript"
}

// extractImports walks the top-level import statements and re-exports and
// emits one dependency edge per referenced module, plus any infrastructure
// nodes/edges classified from each import path.
func extractImports(root *sitter.Node, src []byte, imp importer) ([]*model.Node, []*model.Edge) {
	modID := imp.modID
	var nodes []*model.Node
	var edges []*model.Edge
	byTarget := make(map[string]*model.Edge)
	for i := 0; i < int(root.ChildCount()); i++ {
		ref, ok := moduleReference(root.Child(i), src)
		if !ok {
			continue
		}
		target := imp.target(importSpec(ref.path))
		edge := byTarget[target]
		if edge == nil {
			edge = &model.Edge{
				Source:     modID,
				Target:     target,
				Type:       model.EdgeDependency,
				Label:      ref.path,
				Confidence: 0.9,
			}
			byTarget[target] = edge
			edges = append(edges, edge)
		}
		recordNames(edge, ref)
		infraNodes, infraEdges := common.ClassifyImport(ref.path, modID, infraPatterns, "/")
		nodes = append(nodes, infraNodes...)
		edges = append(edges, infraEdges...)
	}
	return nodes, edges
}

// extractImportSource gets the import path string from an import_statement node.
func extractImportSource(node *sitter.Node, src []byte) string {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "string" || child.Type() == "string_fragment" {
			return stripQuotes(child.Content(src))
		}
	}
	// Try named child "source"
	source := node.ChildByFieldName("source")
	if source != nil {
		return stripQuotes(source.Content(src))
	}
	return ""
}

func stripQuotes(s string) string {
	s = strings.TrimPrefix(s, "'")
	s = strings.TrimSuffix(s, "'")
	s = strings.TrimPrefix(s, "\"")
	s = strings.TrimSuffix(s, "\"")
	return s
}

// infraPatterns defines TypeScript infrastructure package patterns.
var infraPatterns = []common.InfraPattern{
	{
		Packages: []string{"pg", "knex", "prisma", "@prisma/client", "typeorm", "sequelize", "mongoose", "mongodb", "mysql2", "better-sqlite3", "drizzle-orm", "mikro-orm"},
		NodeType: model.NodeDatabase,
		EdgeType: model.EdgeReadWrite,
		NodeID:   "infra:database",
		NodeName: "Database",
	},
	{
		Packages: []string{"amqplib", "kafkajs", "bullmq", "bull", "@google-cloud/pubsub", "nats", "@azure/service-bus"},
		NodeType: model.NodeQueue,
		EdgeType: model.EdgePublish,
		NodeID:   "infra:queue",
		NodeName: "Message Queue",
	},
	{
		Packages: []string{"redis", "ioredis", "@redis/client", "memcached", "keyv"},
		NodeType: model.NodeCache,
		EdgeType: model.EdgeReadWrite,
		NodeID:   "infra:cache",
		NodeName: "Cache",
	},
	{
		Packages: []string{"axios", "node-fetch", "got", "undici", "superagent", "@apollo/client", "graphql-request"},
		NodeType: model.NodeExternalAPI,
		EdgeType: model.EdgeAPICall,
		NodeID:   "infra:external_api",
		NodeName: "External API",
	},
}

// HTTP method names that indicate route registration.
var httpMethods = map[string]bool{
	"get": true, "post": true, "put": true, "delete": true, "patch": true,
	"options": true, "head": true, "all": true, "use": true, "route": true,
}

// frameworkPackages maps npm package names to framework labels.
var frameworkPackages = map[string]string{
	"express":        "express",
	"fastify":        "fastify",
	"koa":            "koa",
	"hapi":           "hapi",
	"@hapi/hapi":     "hapi",
	"restify":        "restify",
	"@nestjs/common": "nestjs",
	"@nestjs/core":   "nestjs",
}

// nestjsRouteDecorators maps NestJS HTTP method decorator names to HTTP methods.
var nestjsRouteDecorators = map[string]string{
	"Get": "GET", "Post": "POST", "Put": "PUT",
	"Delete": "DELETE", "Patch": "PATCH", "All": "ALL",
	"Head": "HEAD", "Options": "OPTIONS",
}

// detectFramework checks imports to determine the web framework in use.
func detectFramework(root *sitter.Node, src []byte) string {
	for i := 0; i < int(root.ChildCount()); i++ {
		child := root.Child(i)
		if child.Type() != "import_statement" {
			continue
		}
		importPath := extractImportSource(child, src)
		if fw, ok := frameworkPackages[importPath]; ok {
			return fw
		}
	}
	return "unknown"
}

// fileCtx bundles the per-file context an analyzer step needs to emit endpoint
// nodes/edges. Reduces extractRoutes from 5 positional args to 2.
type fileCtx struct {
	src       []byte
	modID     string
	scanRoot  string // absolute scan root; "" when unknown
	filePath  string
	framework string
}

// locatedID builds a node ID for something found at a line of the file:
// "<kind>:<root-relative path>:<line>". Without a scan root it falls back to
// the bare file name, which collides for same-named files in different folders.
func (c fileCtx) locatedID(kind string, line int) string {
	file := filepath.Base(c.filePath)
	if rel, ok := common.RelToRoot(c.scanRoot, c.filePath); ok {
		file = rel
	}
	return fmt.Sprintf("%s:%s:%d", kind, file, line)
}

func extractRoutes(root *sitter.Node, ctx fileCtx) ([]*model.Node, []*model.Edge) {
	var nodes []*model.Node
	var edges []*model.Edge

	common.WalkTree(root, func(node *sitter.Node) {
		method, route, ok := matchRouteCall(node, ctx)
		if !ok {
			return
		}
		line := int(node.StartPoint().Row) + 1
		endpointID := ctx.locatedID("endpoint", line)

		nodes = append(nodes, &model.Node{
			ID:       endpointID,
			Name:     fmt.Sprintf("%s %s", strings.ToUpper(method), route),
			Type:     model.NodeEndpoint,
			Language: "typescript",
			Path:     ctx.filePath,
			Properties: map[string]string{
				"method":    method,
				"route":     route,
				"line":      fmt.Sprintf("%d", line),
				"framework": ctx.framework,
			},
		})
		edges = append(edges, &model.Edge{
			Source:     ctx.modID,
			Target:     endpointID,
			Type:       model.EdgeAPICall,
			Label:      "serves",
			Confidence: 0.85,
		})
	})

	return nodes, edges
}

// routerReceivers are the names a router or app object usually goes by.
var routerReceivers = map[string]bool{
	"app": true, "router": true, "server": true, "fastify": true,
	"route": true, "routes": true, "instance": true,
}

// matchRouteCall recognizes router.get('/path', handler) style calls and
// returns (method, route, true). Anything else returns ok=false.
//
// A method name alone is not enough: form.get('file') and
// headers.get('content-type') have the same shape. See isRouteRegistration.
func matchRouteCall(node *sitter.Node, ctx fileCtx) (method, route string, ok bool) {
	if node.Type() != "call_expression" {
		return "", "", false
	}
	fn := node.ChildByFieldName("function")
	if fn == nil || fn.Type() != "member_expression" {
		return "", "", false
	}
	prop := fn.ChildByFieldName("property")
	if prop == nil {
		return "", "", false
	}
	method = strings.ToLower(prop.Content(ctx.src))
	if !httpMethods[method] {
		return "", "", false
	}
	route, hasArg := firstStringArg(node, ctx.src)
	if !hasArg {
		return "", "", false
	}
	call := routeCall{
		receiver: receiverName(fn.ChildByFieldName("object"), ctx.src),
		route:    route,
		argCount: argCount(node),
		inWebApp: ctx.framework != "unknown",
	}
	if !call.isRouteRegistration() {
		return "", "", false
	}
	return method, route, true
}

// routeCall is what is known about an x.get('...') shaped call.
type routeCall struct {
	receiver string // last name of the object the method is called on
	route    string // first argument
	argCount int
	inWebApp bool // the file imports a web framework
}

// isRouteRegistration separates route registrations from other calls to a
// method named get, post, delete and so on.
//
//   - A route that looks like a path ("/users", "*") counts when the receiver
//     is a known router name, the file imports a web framework, or the call
//     also passes a handler. HTTP client receivers (axios.get('/users')) are
//     outbound calls unless the file imports a web framework.
//   - Any other string ('users') counts only on a known router name with a
//     handler, which leaves out app.get('env') and form.get('file').
func (c routeCall) isRouteRegistration() bool {
	known := routerReceivers[c.receiver]
	hasHandler := c.argCount >= 2
	if !strings.HasPrefix(c.route, "/") && c.route != "*" {
		return known && hasHandler
	}
	if httpClientObjects[c.receiver] && !c.inWebApp {
		return false
	}
	return known || c.inWebApp || hasHandler
}

// receiverName returns the last name in the object a method is called on:
// "router" for router.get, "app" for this.app.get, "" for a call result.
func receiverName(obj *sitter.Node, src []byte) string {
	if obj == nil {
		return ""
	}
	switch obj.Type() {
	case "identifier":
		return obj.Content(src)
	case "member_expression":
		if prop := obj.ChildByFieldName("property"); prop != nil {
			return prop.Content(src)
		}
	}
	return ""
}

// argCount returns the number of arguments passed to a call_expression.
func argCount(call *sitter.Node) int {
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return 0
	}
	return int(args.NamedChildCount())
}

// moduleSkippedForSize builds a module node for a TypeScript file past the
// size cap. The module is visible in the graph; no parsing or extraction runs.
func moduleSkippedForSize(root, path string, size int64) *model.Node {
	return &model.Node{
		ID:       scanFile{root: root, path: path}.id(),
		Name:     scanFile{root: root, path: path}.name(),
		Type:     model.NodeModule,
		Language: languageOf(path),
		Path:     filepath.Dir(path),
		Properties: map[string]string{
			"skipped":      "size",
			"size_bytes":   fmt.Sprintf("%d", size),
			"max_capacity": fmt.Sprintf("%d", maxFileBytes),
		},
	}
}
