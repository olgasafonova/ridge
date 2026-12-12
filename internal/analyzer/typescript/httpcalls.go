package typescript

import (
	"fmt"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"

	"github.com/olgasafonova/ridge/internal/analyzer/common"
	"github.com/olgasafonova/ridge/internal/model"
)

// httpClientObjects are receiver/object names that indicate HTTP client calls.
var httpClientObjects = map[string]bool{
	"axios": true, "http": true, "client": true, "api": true,
}

// extractHTTPCalls detects outbound HTTP calls (fetch, axios.get, etc.). A
// call to an absolute URL creates a service node for the target host. A call
// to a path on the same origin (fetch('/api/analyze')) emits an edge to a
// "route:<METHOD> <path>" placeholder, which the graph resolves to the
// endpoint serving that path.
func extractHTTPCalls(root *sitter.Node, ctx fileCtx) ([]*model.Node, []*model.Edge) {
	var nodes []*model.Node
	var edges []*model.Edge

	common.WalkTree(root, func(node *sitter.Node) {
		if node.Type() != "call_expression" {
			return
		}
		method, ok := httpCallMethod(node, ctx.src)
		if !ok {
			return
		}
		rawURL, ok := firstURLArg(node, ctx.src)
		if !ok {
			return
		}
		edge := &model.Edge{
			Source:     ctx.modID,
			Type:       model.EdgeAPICall,
			Label:      method + " " + rawURL,
			Confidence: 0.7,
			Properties: map[string]string{
				"url":  rawURL,
				"line": fmt.Sprintf("%d", int(node.StartPoint().Row)+1),
			},
		}
		if isSameOriginPath(rawURL) {
			edge.Target = model.RouteTarget(method, rawURL)
			edges = append(edges, edge)
			return
		}
		host, ok := common.ParseServiceFromURL(strings.ReplaceAll(rawURL, model.RouteWildcard, "x"))
		if !ok {
			return
		}
		edge.Target = "service:" + host
		nodes = append(nodes, &model.Node{
			ID:   edge.Target,
			Name: host,
			Type: model.NodeExternalAPI,
			Properties: map[string]string{
				"detected_via": "http_call",
			},
		})
		edges = append(edges, edge)
	})

	return nodes, edges
}

// isSameOriginPath reports whether url is a path on the app's own origin.
func isSameOriginPath(url string) bool {
	return strings.HasPrefix(url, "/") && !strings.HasPrefix(url, "//")
}

// httpCallMethod returns the HTTP method for a call_expression, or ok=false
// if it isn't a recognized HTTP client invocation (fetch / axios.get / etc.).
func httpCallMethod(call *sitter.Node, src []byte) (string, bool) {
	fn := call.ChildByFieldName("function")
	if fn == nil {
		return "", false
	}
	switch fn.Type() {
	case "identifier":
		if fn.Content(src) == "fetch" {
			return fetchMethod(call, src), true
		}
		return "", false
	case "member_expression":
		return memberHTTPMethod(fn, src)
	}
	return "", false
}

// fetchMethod reads the method from fetch(url, { method: 'POST' }). GET is
// the default when no options object names one.
func fetchMethod(call *sitter.Node, src []byte) string {
	if m := stringProperty(fetchOptions(call), "method", src); m != "" {
		return strings.ToUpper(m)
	}
	return "GET"
}

// fetchOptions returns the options object literal passed as the second
// argument of a fetch call, or nil.
func fetchOptions(call *sitter.Node) *sitter.Node {
	args := call.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() < 2 {
		return nil
	}
	if opts := args.NamedChild(1); opts.Type() == "object" {
		return opts
	}
	return nil
}

// stringProperty returns the string literal assigned to key in an object
// literal, or "" when obj is nil or has no such property.
func stringProperty(obj *sitter.Node, key string, src []byte) string {
	if obj == nil {
		return ""
	}
	for i := 0; i < int(obj.NamedChildCount()); i++ {
		pair := obj.NamedChild(i)
		if pair.Type() != "pair" || propertyName(pair.ChildByFieldName("key"), src) != key {
			continue
		}
		if value := pair.ChildByFieldName("value"); value != nil {
			return extractStringLiteral(value, src)
		}
	}
	return ""
}

// propertyName returns an object key without its quotes; "" for a nil node.
func propertyName(key *sitter.Node, src []byte) string {
	if key == nil {
		return ""
	}
	return stripQuotes(key.Content(src))
}

func memberHTTPMethod(fn *sitter.Node, src []byte) (string, bool) {
	obj := fn.ChildByFieldName("object")
	prop := fn.ChildByFieldName("property")
	if obj == nil || prop == nil {
		return "", false
	}
	propName := strings.ToLower(prop.Content(src))
	if !httpClientObjects[obj.Content(src)] || !httpMethods[propName] {
		return "", false
	}
	return strings.ToUpper(propName), true
}

// firstStringArg returns the first string-literal argument to a call_expression.
func firstStringArg(call *sitter.Node, src []byte) (string, bool) {
	firstArg := firstArg(call)
	if firstArg == nil {
		return "", false
	}
	s := extractStringLiteral(firstArg, src)
	return s, s != ""
}

// firstURLArg returns the first argument of an HTTP call as a URL. See
// urlReader for what is read: literals, templates with each unknown ${...}
// replaced by model.RouteWildcard, and const bindings in the same file.
func firstURLArg(call *sitter.Node, src []byte) (string, bool) {
	arg := firstArg(call)
	if arg == nil {
		return "", false
	}
	s := urlReader{src: src, hops: maxURLHops}.value(arg)
	return s, s != ""
}

func firstArg(call *sitter.Node) *sitter.Node {
	args := call.ChildByFieldName("arguments")
	if args == nil || args.ChildCount() < 2 {
		return nil
	}
	return args.Child(1) // Child(0) is "("
}

// extractStringLiteral extracts a string value from a tree-sitter string node.
func extractStringLiteral(node *sitter.Node, src []byte) string {
	if node.Type() == "string" {
		// String node contains quote children + string_fragment
		for i := 0; i < int(node.ChildCount()); i++ {
			child := node.Child(i)
			if child.Type() == "string_fragment" {
				return child.Content(src)
			}
		}
		// Fallback: strip quotes from the full content
		return stripQuotes(node.Content(src))
	}
	return ""
}
