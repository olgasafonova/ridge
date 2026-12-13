// Package python provides Python analysis using tree-sitter.
// Detects imports, HTTP endpoints (Flask, FastAPI, Django), database connections, and messaging patterns.
package python

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/python"

	"github.com/olgasafonova/ridge/internal/analyzer/common"
	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// Analyzer implements the scanner.Analyzer interface for Python files.
type Analyzer struct {
	parser *sitter.Parser
}

// New creates a Python analyzer with a tree-sitter parser.
func New() *Analyzer {
	p := sitter.NewParser()
	p.SetLanguage(python.GetLanguage())
	return &Analyzer{parser: p}
}

// Extensions returns Python file extensions.
func (a *Analyzer) Extensions() []string {
	return []string{".py"}
}

// Language returns "python".
func (a *Analyzer) Language() string {
	return "python"
}

// Clone returns an independent copy with a fresh tree-sitter parser.
// Tree-sitter parsers are not thread-safe; each goroutine needs its own.
func (a *Analyzer) Clone() scanner.Analyzer {
	return New()
}

// pyAnalyzerVersion is the cache-invalidation key for this analyzer. Bump it
// when emitted Nodes/Edges change shape or when detector logic changes
// (added/removed framework, new infra classification, schema migrations).
const pyAnalyzerVersion = "py-v3"

// Signature returns the analyzer's behavior version used for cache invalidation.
func (a *Analyzer) Signature() string {
	return pyAnalyzerVersion
}

// maxFileBytes caps source size before parsing. Files past the cap return a
// module stub with skipped=size, matching the markdown analyzer convention.
// Bounds memory and parser work even with WalkTree's iterative walk.
const maxFileBytes = 5 * 1024 * 1024 // 5 MB

// Analyze parses a Python file with no scan root. Module and endpoint IDs fall
// back to the parent-folder and bare-file-name forms; the scanner uses
// AnalyzeRooted instead.
func (a *Analyzer) Analyze(path string) ([]*model.Node, []*model.Edge, error) {
	return a.AnalyzeRooted("", path)
}

// AnalyzeRooted parses a Python file and extracts architectural elements.
// With a scan root, module and endpoint IDs are built from the root-relative
// path, so every file gets its own nodes.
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

	pf := pyFile{src: source(src), modID: file.ModuleID(), file: file}
	pf.framework = pf.src.detectFramework(root)

	nodes := []*model.Node{{
		ID:       pf.modID,
		Name:     file.ModuleName(),
		Type:     model.NodeModule,
		Language: "python",
		Path:     filepath.Dir(path),
	}}
	var edges []*model.Edge

	importNodes, importEdges := pf.extractImports(root)
	nodes = append(nodes, importNodes...)
	edges = append(edges, importEdges...)

	// Route handlers (Flask/FastAPI decorators)
	routeNodes, routeEdges := pf.extractRoutes(root)
	nodes = append(nodes, routeNodes...)
	edges = append(edges, routeEdges...)

	// Django URL patterns (urls.py files with path()/re_path() calls)
	if strings.HasSuffix(filepath.Base(path), "urls.py") {
		djangoNodes, djangoEdges := pf.extractDjangoURLPatterns(root)
		nodes = append(nodes, djangoNodes...)
		edges = append(edges, djangoEdges...)
	}

	// Outbound HTTP client calls
	callNodes, callEdges := pf.extractHTTPCalls(root)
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

// pyFile is one parsed Python file: its source, module ID, location, and the
// web framework its imports name.
type pyFile struct {
	src       source
	modID     string
	file      common.SourceFile
	framework string
}

// extractImports walks the root's children for import and from-import statements.
func (f pyFile) extractImports(root *sitter.Node) ([]*model.Node, []*model.Edge) {
	var nodes []*model.Node
	var edges []*model.Edge

	for i := 0; i < int(root.ChildCount()); i++ {
		importPath := f.src.importPath(root.Child(i))
		if importPath == "" {
			continue
		}

		edges = append(edges, &model.Edge{
			Source:     f.modID,
			Target:     "import:" + importPath,
			Type:       model.EdgeDependency,
			Label:      importPath,
			Confidence: 0.9,
		})

		infraNodes, infraEdges := common.ClassifyImport(importPath, f.modID, infraPatterns, ".")
		nodes = append(nodes, infraNodes...)
		edges = append(edges, infraEdges...)
	}

	return nodes, edges
}

// importPath returns the module an import or from-import statement names
// (import os, from flask import Flask), or "" for any other node.
func (s source) importPath(stmt *sitter.Node) string {
	switch stmt.Type() {
	case "import_statement":
		return s.dottedName(stmt)
	case "import_from_statement":
		return s.fromModule(stmt)
	}
	return ""
}

// dottedName gets the module name from an import_statement.
func (s source) dottedName(node *sitter.Node) string {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "dotted_name" {
			return s.text(child)
		}
	}
	return ""
}

// fromModule gets the module name from an import_from_statement.
func (s source) fromModule(node *sitter.Node) string {
	if moduleName := node.ChildByFieldName("module_name"); moduleName != nil {
		return s.text(moduleName)
	}
	// Fallback: the first dotted_name child.
	return s.dottedName(node)
}

// infraPatterns defines Python infrastructure package patterns.
var infraPatterns = []common.InfraPattern{
	{
		Packages: []string{"sqlalchemy", "django.db", "pymongo", "psycopg2", "mysql.connector", "sqlite3", "tortoise", "peewee", "databases", "asyncpg"},
		NodeType: model.NodeDatabase,
		EdgeType: model.EdgeReadWrite,
		NodeID:   "infra:database",
		NodeName: "Database",
	},
	{
		Packages: []string{"celery", "kombu", "pika", "kafka", "rq", "dramatiq"},
		NodeType: model.NodeQueue,
		EdgeType: model.EdgePublish,
		NodeID:   "infra:queue",
		NodeName: "Message Queue",
	},
	{
		Packages: []string{"redis", "pymemcache", "aiocache", "django.core.cache", "cachetools"},
		NodeType: model.NodeCache,
		EdgeType: model.EdgeReadWrite,
		NodeID:   "infra:cache",
		NodeName: "Cache",
	},
	{
		Packages: []string{"requests", "httpx", "aiohttp", "urllib3", "httplib2"},
		NodeType: model.NodeExternalAPI,
		EdgeType: model.EdgeAPICall,
		NodeID:   "infra:external_api",
		NodeName: "External API",
	},
}

// HTTP methods recognized as route decorators.
var httpMethods = map[string]bool{
	"route": true, "get": true, "post": true, "put": true, "delete": true, "patch": true,
	"options": true, "head": true,
}

// detectFramework checks imports to determine the web framework in use.
func (s source) detectFramework(root *sitter.Node) string {
	for i := 0; i < int(root.ChildCount()); i++ {
		importPath := s.importPath(root.Child(i))
		if strings.HasPrefix(importPath, "fastapi") {
			return "fastapi"
		}
		if strings.HasPrefix(importPath, "flask") {
			return "flask"
		}
	}
	return "unknown"
}

// extractRoutes finds Flask/FastAPI route decorators.
func (f pyFile) extractRoutes(root *sitter.Node) ([]*model.Node, []*model.Edge) {
	var nodes []*model.Node
	var edges []*model.Edge

	common.WalkTree(root, func(node *sitter.Node) {
		if node.Type() != "decorated_definition" {
			return
		}
		for i := 0; i < int(node.ChildCount()); i++ {
			child := node.Child(i)
			if child.Type() != "decorator" {
				continue
			}
			if n, e, ok := f.routeFromDecorator(child, node); ok {
				nodes = append(nodes, n)
				edges = append(edges, e)
			}
		}
	})

	return nodes, edges
}

// decoratorRoute is the HTTP method and path of a route decorator such as
// @app.get('/users'). An empty path means no route was found.
type decoratorRoute struct {
	method string
	path   string
}

// routeFromDecorator parses one decorator and returns the endpoint node,
// "serves" edge, and ok=true when the decorator carries an HTTP route.
func (f pyFile) routeFromDecorator(decorator, defNode *sitter.Node) (*model.Node, *model.Edge, bool) {
	route := f.src.decoratorRoute(decorator)
	if route.path == "" {
		return nil, nil, false
	}
	line := int(defNode.StartPoint().Row) + 1
	endpointID := f.file.EndpointID(line)

	node := &model.Node{
		ID:       endpointID,
		Name:     fmt.Sprintf("%s %s", strings.ToUpper(route.method), route.path),
		Type:     model.NodeEndpoint,
		Language: "python",
		Path:     f.file.Path,
		Properties: map[string]string{
			"method":    route.method,
			"route":     route.path,
			"line":      fmt.Sprintf("%d", line),
			"framework": f.frameworkFor(route),
		},
	}
	edge := &model.Edge{
		Source:     f.modID,
		Target:     endpointID,
		Type:       model.EdgeAPICall,
		Label:      "serves",
		Confidence: 0.85,
	}
	return node, edge, true
}

// frameworkFor picks a concrete framework label when import detection
// returned "unknown": "route" is Flask-typical, anything else maps to FastAPI.
func (f pyFile) frameworkFor(route decoratorRoute) string {
	if f.framework != "unknown" {
		return f.framework
	}
	if route.method == "route" {
		return "flask"
	}
	return "fastapi"
}

// decoratorRoute parses a decorator like @app.route('/path') or @app.get('/path').
func (s source) decoratorRoute(decorator *sitter.Node) decoratorRoute {
	var route decoratorRoute
	common.WalkTree(decorator, func(node *sitter.Node) {
		if route.path != "" {
			return // already found
		}
		if found, ok := s.routeCall(node); ok {
			route = found
		}
	})
	return route
}

// routeCall recognizes a tree-sitter call node as @app.<httpmethod>('/path')
// and returns the route and true on success.
func (s source) routeCall(node *sitter.Node) (decoratorRoute, bool) {
	if node.Type() != "call" {
		return decoratorRoute{}, false
	}
	fn := node.ChildByFieldName("function")
	if fn == nil || fn.Type() != "attribute" {
		return decoratorRoute{}, false
	}
	attr := fn.ChildByFieldName("attribute")
	if attr == nil {
		return decoratorRoute{}, false
	}
	methodName := strings.ToLower(s.text(attr))
	if !httpMethods[methodName] {
		return decoratorRoute{}, false
	}
	args := node.ChildByFieldName("arguments")
	if args == nil {
		return decoratorRoute{}, false
	}
	path := s.firstStringArg(args)
	if path == "" {
		return decoratorRoute{}, false
	}
	return decoratorRoute{method: methodName, path: path}, true
}

// firstStringArg finds the first string literal in an argument_list node.
func (s source) firstStringArg(args *sitter.Node) string {
	for i := 0; i < int(args.ChildCount()); i++ {
		child := args.Child(i)
		if child.Type() == "string" {
			return s.stringValue(child)
		}
	}
	return ""
}

// djangoURLFuncs are Django URL routing functions.
var djangoURLFuncs = map[string]bool{
	"path":    true,
	"re_path": true,
}

// djangoURLCall describes one matched Django path()/re_path() invocation.
type djangoURLCall struct {
	funcName string
	route    string
	line     int
}

// djangoURLCall recognizes a tree-sitter call node as path('/x', ...) or
// re_path(r'^x$', ...) and returns the parsed call or ok=false.
func (s source) djangoURLCall(node *sitter.Node) (djangoURLCall, bool) {
	if node.Type() != "call" {
		return djangoURLCall{}, false
	}
	fn := node.ChildByFieldName("function")
	if fn == nil {
		return djangoURLCall{}, false
	}
	funcName := s.djangoFuncName(fn)
	if !djangoURLFuncs[funcName] {
		return djangoURLCall{}, false
	}
	args := node.ChildByFieldName("arguments")
	if args == nil {
		return djangoURLCall{}, false
	}
	route := s.firstStringArg(args)
	if route == "" {
		return djangoURLCall{}, false
	}
	return djangoURLCall{
		funcName: funcName,
		route:    route,
		line:     int(node.StartPoint().Row) + 1,
	}, true
}

// djangoFuncName returns the bare callee name for an identifier-form call
// (path) or the right-hand side of an attribute-form call (urls.path).
func (s source) djangoFuncName(fn *sitter.Node) string {
	switch fn.Type() {
	case "identifier":
		return s.text(fn)
	case "attribute":
		if attr := fn.ChildByFieldName("attribute"); attr != nil {
			return s.text(attr)
		}
	}
	return ""
}

// extractDjangoURLPatterns finds Django path()/re_path() calls in urls.py files.
func (f pyFile) extractDjangoURLPatterns(root *sitter.Node) ([]*model.Node, []*model.Edge) {
	var nodes []*model.Node
	var edges []*model.Edge

	common.WalkTree(root, func(node *sitter.Node) {
		call, ok := f.src.djangoURLCall(node)
		if !ok {
			return
		}
		endpointID := f.file.EndpointID(call.line)
		nodes = append(nodes, &model.Node{
			ID:       endpointID,
			Name:     fmt.Sprintf("URL %s", call.route),
			Type:     model.NodeEndpoint,
			Language: "python",
			Path:     f.file.Path,
			Properties: map[string]string{
				"method":    call.funcName,
				"route":     call.route,
				"line":      fmt.Sprintf("%d", call.line),
				"framework": "django",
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

// httpClientObjects are receiver names that indicate HTTP client calls in Python.
var httpClientObjects = map[string]bool{
	"requests": true, "httpx": true, "session": true, "client": true,
}

// httpCall describes one matched outbound HTTP client call. Empty host means
// the call did not match the recognized client/method/URL pattern.
type httpCall struct {
	host   string
	method string
	rawURL string
	line   int
}

// httpClientCallSyntax holds the parsed shape of a "<receiver>.<method>(<args>)"
// invocation. Both inner nodes are non-nil on a match.
type httpClientCallSyntax struct {
	args   *sitter.Node
	method string
}

// httpClientCallSyntax recognizes a call node as `<obj>.<method>(...)`
// where obj is a known HTTP client receiver and method is an HTTP verb.
func (s source) httpClientCallSyntax(node *sitter.Node) (httpClientCallSyntax, bool) {
	obj, attr := callAttribute(node)
	if obj == nil || attr == nil {
		return httpClientCallSyntax{}, false
	}
	methodName := strings.ToLower(s.text(attr))
	if !httpClientObjects[s.text(obj)] || !httpMethods[methodName] {
		return httpClientCallSyntax{}, false
	}
	args := node.ChildByFieldName("arguments")
	if args == nil {
		return httpClientCallSyntax{}, false
	}
	return httpClientCallSyntax{args: args, method: methodName}, true
}

// callAttribute returns the object and attribute nodes of a call whose
// function is an attribute access (`<obj>.<attr>(...)`), or nils when the
// node is not that shape.
func callAttribute(node *sitter.Node) (obj, attr *sitter.Node) {
	if node.Type() != "call" {
		return nil, nil
	}
	fn := node.ChildByFieldName("function")
	if fn == nil || fn.Type() != "attribute" {
		return nil, nil
	}
	return fn.ChildByFieldName("object"), fn.ChildByFieldName("attribute")
}

// httpClientCall recognizes a tree-sitter call node as an outbound HTTP
// client invocation (requests.get, httpx.post, …) and returns the parsed call
// or ok=false. Pulled out of extractHTTPCalls so the WalkTree callback reads
// as a single dispatch.
func (s source) httpClientCall(node *sitter.Node) (httpCall, bool) {
	syntax, ok := s.httpClientCallSyntax(node)
	if !ok {
		return httpCall{}, false
	}
	rawURL := s.firstStringArg(syntax.args)
	if rawURL == "" {
		return httpCall{}, false
	}
	host, ok := common.ParseServiceFromURL(rawURL)
	if !ok {
		return httpCall{}, false
	}
	return httpCall{
		host:   host,
		method: syntax.method,
		rawURL: rawURL,
		line:   int(node.StartPoint().Row) + 1,
	}, true
}

// extractHTTPCalls detects outbound HTTP calls (requests.get, httpx.post, etc.)
// and creates service nodes for target hosts.
func (f pyFile) extractHTTPCalls(root *sitter.Node) ([]*model.Node, []*model.Edge) {
	var nodes []*model.Node
	var edges []*model.Edge

	common.WalkTree(root, func(node *sitter.Node) {
		call, ok := f.src.httpClientCall(node)
		if !ok {
			return
		}
		serviceID := "service:" + call.host
		nodes = append(nodes, &model.Node{
			ID:   serviceID,
			Name: call.host,
			Type: model.NodeExternalAPI,
			Properties: map[string]string{
				"detected_via": "http_call",
			},
		})
		edges = append(edges, &model.Edge{
			Source:     f.modID,
			Target:     serviceID,
			Type:       model.EdgeAPICall,
			Label:      strings.ToUpper(call.method) + " " + call.rawURL,
			Confidence: 0.7,
			Properties: map[string]string{
				"url":  call.rawURL,
				"line": fmt.Sprintf("%d", call.line),
			},
		})
	})

	return nodes, edges
}

// moduleSkippedForSize builds a module node for a Python file past the size
// cap. The module is visible in the graph; no parsing or extraction runs.
func moduleSkippedForSize(file common.SourceFile, info os.FileInfo) *model.Node {
	return &model.Node{
		ID:       file.ModuleID(),
		Name:     file.ModuleName(),
		Type:     model.NodeModule,
		Language: "python",
		Path:     filepath.Dir(file.Path),
		Properties: map[string]string{
			"skipped":      "size",
			"size_bytes":   fmt.Sprintf("%d", info.Size()),
			"max_capacity": fmt.Sprintf("%d", maxFileBytes),
		},
	}
}

// stringValue returns the text between a Python string literal's opening
// token (any r/b/f/u prefix plus the quotes) and its closing quotes. An
// f-string keeps its {placeholders}. A literal tree-sitter could not split
// is returned whole.
func (s source) stringValue(literal *sitter.Node) string {
	start := findChildByType(literal, "string_start")
	end := findChildByType(literal, "string_end")
	if start == nil || end == nil {
		return s.text(literal)
	}
	return string(s[start.EndByte():end.StartByte()])
}

// findChildByType returns the first direct child with the given type, or nil.
func findChildByType(node *sitter.Node, typ string) *sitter.Node {
	for i := 0; i < int(node.ChildCount()); i++ {
		if child := node.Child(i); child.Type() == typ {
			return child
		}
	}
	return nil
}
