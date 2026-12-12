package typescript

import (
	"fmt"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"

	"github.com/olgasafonova/ridge/internal/analyzer/common"
	"github.com/olgasafonova/ridge/internal/model"
)

// extractNestJSRoutes detects NestJS @Controller/@Get/@Post decorator patterns
// and creates endpoint nodes. Also detects @Injectable() as service nodes.
func extractNestJSRoutes(root *sitter.Node, ctx fileCtx) ([]*model.Node, []*model.Edge) {
	var nodes []*model.Node
	var edges []*model.Edge

	common.WalkTree(root, func(node *sitter.Node) {
		if node.Type() != "class_declaration" {
			return
		}
		ctrlPath := findControllerPath(node, ctx.src)
		if ctrlPath == "" {
			n, e := extractInjectableService(node, ctx)
			nodes = append(nodes, n...)
			edges = append(edges, e...)
			return
		}
		n, e := extractControllerEndpoints(node, ctx, ctrlPath)
		nodes = append(nodes, n...)
		edges = append(edges, e...)
	})

	return nodes, edges
}

// extractInjectableService emits a service node + provides-edge when classNode
// carries an @Injectable() decorator. Returns nil/nil otherwise.
func extractInjectableService(classNode *sitter.Node, ctx fileCtx) ([]*model.Node, []*model.Edge) {
	if !hasDecorator(classNode, ctx.src, "Injectable") {
		return nil, nil
	}
	className := extractClassName(classNode, ctx.src)
	if className == "" {
		return nil, nil
	}
	line := int(classNode.StartPoint().Row) + 1
	serviceID := ctx.locatedID("service", line)
	node := &model.Node{
		ID:       serviceID,
		Name:     className,
		Type:     model.NodeModule,
		Language: "typescript",
		Path:     ctx.filePath,
		Properties: map[string]string{
			"injectable": "true",
			"framework":  ctx.framework,
			"line":       fmt.Sprintf("%d", line),
		},
	}
	edge := &model.Edge{
		Source:     ctx.modID,
		Target:     serviceID,
		Type:       model.EdgeDependency,
		Label:      "provides",
		Confidence: 0.85,
	}
	return []*model.Node{node}, []*model.Edge{edge}
}

// extractControllerEndpoints walks a class body and emits endpoint nodes for
// every @Get/@Post/etc decorator on a method.
func extractControllerEndpoints(classNode *sitter.Node, ctx fileCtx, ctrlPath string) ([]*model.Node, []*model.Edge) {
	body := classNode.ChildByFieldName("body")
	if body == nil {
		return nil, nil
	}
	var nodes []*model.Node
	var edges []*model.Edge
	var pending []*sitter.Node

	for i := 0; i < int(body.ChildCount()); i++ {
		child := body.Child(i)
		if child.Type() == "decorator" {
			pending = append(pending, child)
			continue
		}
		if child.Type() != "method_definition" {
			pending = nil
			continue
		}
		method, route := methodRoute(pending, child, ctx.src)
		pending = nil
		if method == "" {
			continue
		}
		n, e := buildNestJSEndpoint(child, ctx, joinPaths(ctrlPath, route), method)
		nodes = append(nodes, n)
		edges = append(edges, e)
	}
	return nodes, edges
}

// methodRoute resolves the HTTP method + route for a method_definition, checking
// both sibling decorators (collected in pending) and the method's own children.
func methodRoute(pending []*sitter.Node, method *sitter.Node, src []byte) (string, string) {
	if httpMethod, routePath := findRouteDecorator(pending, src); httpMethod != "" {
		return httpMethod, routePath
	}
	return findRouteDecorator(collectChildDecorators(method), src)
}

func buildNestJSEndpoint(method *sitter.Node, ctx fileCtx, fullPath, httpMethod string) (*model.Node, *model.Edge) {
	line := int(method.StartPoint().Row) + 1
	endpointID := ctx.locatedID("endpoint", line)
	node := &model.Node{
		ID:       endpointID,
		Name:     fmt.Sprintf("%s %s", httpMethod, fullPath),
		Type:     model.NodeEndpoint,
		Language: "typescript",
		Path:     ctx.filePath,
		Properties: map[string]string{
			"method":    strings.ToLower(httpMethod),
			"route":     fullPath,
			"line":      fmt.Sprintf("%d", line),
			"framework": ctx.framework,
		},
	}
	edge := &model.Edge{
		Source:     ctx.modID,
		Target:     endpointID,
		Type:       model.EdgeAPICall,
		Label:      "serves",
		Confidence: 0.85,
	}
	return node, edge
}

// classDecorators returns the decorators attached to classNode, including
// preceding-sibling decorators in the parent (NestJS classes wrapped in
// export_statement carry their decorators as siblings rather than children).
func classDecorators(classNode *sitter.Node) []*sitter.Node {
	decorators := collectChildDecorators(classNode)
	parent := classNode.Parent()
	if parent == nil {
		return decorators
	}
	for i := 0; i < int(parent.ChildCount()); i++ {
		child := parent.Child(i)
		if child == classNode {
			break
		}
		if child.Type() == "decorator" {
			decorators = append(decorators, child)
		}
	}
	return decorators
}

// findControllerPath looks for @Controller('path') on a class_declaration.
// Returns "/" for @Controller() with no argument, or "" if not a controller.
func findControllerPath(classNode *sitter.Node, src []byte) string {
	for _, d := range classDecorators(classNode) {
		name, arg := extractDecoratorInfo(d, src)
		if name != "Controller" {
			continue
		}
		if arg == "" {
			return "/"
		}
		return arg
	}
	return ""
}

// hasDecorator checks if a class has a specific decorator (by name).
func hasDecorator(classNode *sitter.Node, src []byte, decoratorName string) bool {
	for _, d := range classDecorators(classNode) {
		name, _ := extractDecoratorInfo(d, src)
		if name == decoratorName {
			return true
		}
	}
	return false
}

// extractDecoratorInfo extracts the decorator name and first string argument.
// For @Controller('/users') returns ("Controller", "/users").
// For @Get() returns ("Get", "").
func extractDecoratorInfo(decorator *sitter.Node, src []byte) (name, arg string) {
	for i := 0; i < int(decorator.ChildCount()); i++ {
		child := decorator.Child(i)
		switch child.Type() {
		case "call_expression":
			return extractCallDecorator(child, src)
		case "identifier":
			return child.Content(src), ""
		}
	}
	return "", ""
}

func extractCallDecorator(call *sitter.Node, src []byte) (name, arg string) {
	if fn := call.ChildByFieldName("function"); fn != nil && fn.Type() == "identifier" {
		name = fn.Content(src)
	}
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return name, ""
	}
	for j := 0; j < int(args.ChildCount()); j++ {
		argChild := args.Child(j)
		if argChild.Type() == "string" {
			return name, extractStringLiteral(argChild, src)
		}
	}
	return name, ""
}

// extractClassName gets the class name from a class_declaration node.
func extractClassName(node *sitter.Node, src []byte) string {
	nameNode := node.ChildByFieldName("name")
	if nameNode != nil {
		return nameNode.Content(src)
	}
	return ""
}

// findRouteDecorator checks a slice of decorator nodes for NestJS route decorators.
// Returns the HTTP method and route path, or empty strings if none found.
func findRouteDecorator(decorators []*sitter.Node, src []byte) (httpMethod, routePath string) {
	for _, d := range decorators {
		name, arg := extractDecoratorInfo(d, src)
		if method, ok := nestjsRouteDecorators[name]; ok {
			return method, arg
		}
	}
	return "", ""
}

// collectChildDecorators gathers decorator child nodes from a given parent.
func collectChildDecorators(node *sitter.Node) []*sitter.Node {
	var decorators []*sitter.Node
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "decorator" {
			decorators = append(decorators, child)
		}
	}
	return decorators
}

// joinPaths combines a controller base path with a method route path.
func joinPaths(base, route string) string {
	base = strings.TrimSuffix(base, "/")
	if route == "" {
		if base == "" {
			return "/"
		}
		return base
	}
	if !strings.HasPrefix(route, "/") {
		route = "/" + route
	}
	return base + route
}
