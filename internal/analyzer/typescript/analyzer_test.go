package typescript

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

func writeTSFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

// tsSource is a file to analyze: its name and contents.
type tsSource struct {
	name, src string
}

// analyzeTS writes the source to a temporary directory and analyzes it,
// failing the test if the analyzer returns an error.
func analyzeTS(t *testing.T, file tsSource) ([]*model.Node, []*model.Edge) {
	t.Helper()
	nodes, edges, err := New().Analyze(writeTSFile(t, t.TempDir(), file.name, file.src))
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	return nodes, edges
}

// endpoints returns the endpoint nodes.
func endpoints(nodes []*model.Node) []*model.Node {
	var out []*model.Node
	for _, n := range nodes {
		if n.Type == model.NodeEndpoint {
			out = append(out, n)
		}
	}
	return out
}

func nodeOfType(typ model.NodeType) func(*model.Node) bool {
	return func(n *model.Node) bool { return n.Type == typ }
}

func moduleNamed(name string) func(*model.Node) bool {
	return func(n *model.Node) bool { return n.Type == model.NodeModule && n.Name == name }
}

func TestAnalyze_BasicModule(t *testing.T) {
	nodes, edges := analyzeTS(t, tsSource{"app.ts", `import { Router } from 'express';

const router = Router();
export default router;
`})

	if !slices.ContainsFunc(nodes, moduleNamed("app")) {
		t.Fatal("expected to find module node 'app'")
	}
	expressDep := func(e *model.Edge) bool { return e.Type == model.EdgeDependency && e.Label == "express" }
	if !slices.ContainsFunc(edges, expressDep) {
		t.Fatal("expected dependency edge for express import")
	}
}

func TestAnalyze_DetectsDatabase(t *testing.T) {
	nodes, edges := analyzeTS(t, tsSource{"db.ts", `import { Pool } from 'pg';

const pool = new Pool();
`})

	if !slices.ContainsFunc(nodes, nodeOfType(model.NodeDatabase)) {
		t.Fatal("expected database node from pg import")
	}
	if !slices.ContainsFunc(edges, func(e *model.Edge) bool { return e.Type == model.EdgeReadWrite }) {
		t.Fatal("expected read_write edge to database")
	}
}

// Each infrastructure import produces a node of the matching type.
func TestAnalyze_DetectsInfrastructure(t *testing.T) {
	tests := []struct {
		file tsSource
		want model.NodeType
	}{
		{tsSource{"events.ts", "import { Kafka } from 'kafkajs';\n\nconst kafka = new Kafka({ brokers: ['localhost:9092'] });\n"}, model.NodeQueue},
		{tsSource{"cache.ts", "import Redis from 'ioredis';\n\nconst redis = new Redis();\n"}, model.NodeCache},
		{tsSource{"client.ts", "import axios from 'axios';\n\nconst res = await axios.get('/api');\n"}, model.NodeExternalAPI},
	}
	for _, tc := range tests {
		t.Run(tc.file.name, func(t *testing.T) {
			nodes, _ := analyzeTS(t, tc.file)
			if !slices.ContainsFunc(nodes, nodeOfType(tc.want)) {
				t.Fatalf("expected %s node, got %v", tc.want, nodes)
			}
		})
	}
}

func TestAnalyze_DetectsExpressEndpoint(t *testing.T) {
	nodes, _ := analyzeTS(t, tsSource{"routes.ts", `import express from 'express';

const app = express();
app.get('/health', (req, res) => {
  res.json({ status: 'ok' });
});
`})

	eps := endpoints(nodes)
	if len(eps) == 0 {
		t.Fatal("expected endpoint node from app.get('/health', ...)")
	}
	for _, n := range eps {
		if n.Properties["route"] != "/health" || n.Properties["method"] != "get" {
			t.Fatalf("expected get /health, got %s %s", n.Properties["method"], n.Properties["route"])
		}
	}
}

func TestAnalyze_MultipleRoutes(t *testing.T) {
	nodes, _ := analyzeTS(t, tsSource{"api.ts", `import express from 'express';

const app = express();
app.get('/users', getUsers);
app.post('/users', createUser);
app.delete('/users/:id', deleteUser);
`})

	if got := len(endpoints(nodes)); got != 3 {
		t.Fatalf("expected 3 endpoints, got %d", got)
	}
}

func TestAnalyze_TSXFile(t *testing.T) {
	nodes, _ := analyzeTS(t, tsSource{"component.tsx", `import React from 'react';

const App: React.FC = () => {
  return <div>Hello</div>;
};

export default App;
`})

	if !slices.ContainsFunc(nodes, moduleNamed("component")) {
		t.Fatal("expected module node for TSX file")
	}
}

func TestAnalyze_NestJSController(t *testing.T) {
	nodes, _ := analyzeTS(t, tsSource{"users.controller.ts", `import { Controller, Get, Post } from '@nestjs/common';

@Controller('/users')
export class UsersController {
  @Get()
  findAll() {
    return [];
  }

  @Post()
  create() {
    return {};
  }
}
`})

	var methods []string
	for _, n := range endpoints(nodes) {
		if n.Properties["framework"] != "nestjs" {
			t.Fatalf("expected framework nestjs, got %s", n.Properties["framework"])
		}
		methods = append(methods, n.Properties["method"])
	}
	slices.Sort(methods)
	if got := strings.Join(methods, ","); got != "get,post" {
		t.Fatalf("expected get and post endpoints, got %v", methods)
	}
}

func TestAnalyze_NestJSControllerPath(t *testing.T) {
	nodes, _ := analyzeTS(t, tsSource{"items.controller.ts", `import { Controller, Get, Post, Delete } from '@nestjs/common';

@Controller('/items')
export class ItemsController {
  @Get(':id')
  findOne() {}

  @Post('batch')
  createBatch() {}

  @Delete(':id')
  remove() {}
}
`})

	routes := map[string]string{}
	for _, n := range endpoints(nodes) {
		routes[n.Properties["method"]] = n.Properties["route"]
	}
	want := map[string]string{
		"get":    "/items/:id",
		"post":   "/items/batch",
		"delete": "/items/:id",
	}
	for method, wantRoute := range want {
		if got := routes[method]; got != wantRoute {
			t.Fatalf("expected %s route %q, got %q (all: %v)", method, wantRoute, got, routes)
		}
	}
}

func TestAnalyze_NestJSInjectable(t *testing.T) {
	nodes, edges := analyzeTS(t, tsSource{"users.service.ts", `import { Injectable } from '@nestjs/common';

@Injectable()
export class UsersService {
  findAll() {
    return [];
  }
}
`})

	i := slices.IndexFunc(nodes, func(n *model.Node) bool { return n.Properties["injectable"] == "true" })
	if i < 0 {
		t.Fatal("expected to find @Injectable service node")
	}
	if nodes[i].Name != "UsersService" {
		t.Fatalf("expected injectable name UsersService, got %s", nodes[i].Name)
	}
	if !slices.ContainsFunc(edges, func(e *model.Edge) bool { return e.Label == "provides" }) {
		t.Fatal("expected 'provides' edge for injectable service")
	}
}

func TestAnalyze_InvalidFile(t *testing.T) {
	// tree-sitter recovers gracefully from parse errors; should not crash
	analyzeTS(t, tsSource{"bad.ts", `}{}{not valid anything at all {{{{`})
}

func TestExtensions(t *testing.T) {
	exts := New().Extensions()
	slices.Sort(exts)
	if got := strings.Join(exts, " "); got != ".svelte .ts .tsx" {
		t.Fatalf("expected .ts, .tsx and .svelte, got %v", exts)
	}
}

func TestLanguage(t *testing.T) {
	if got := New().Language(); got != "typescript" {
		t.Fatalf("expected 'typescript', got %s", got)
	}
}

// TestAnalyze_OversizedFileSkipsParsing verifies that files past maxFileBytes
// return a stub module node with skipped=size and no edges. Defends against
// the same DoS surface as the Python analyzer; see beads-he5.
func TestAnalyze_OversizedFileSkipsParsing(t *testing.T) {
	nodes, edges := analyzeTS(t, tsSource{"huge.ts", strings.Repeat(" ", maxFileBytes+1024)})

	if len(nodes) != 1 || len(edges) != 0 {
		t.Fatalf("want 1 stub node and 0 edges over cap, got %d nodes, %d edges", len(nodes), len(edges))
	}
	if nodes[0].Type != model.NodeModule || nodes[0].Properties["skipped"] != "size" {
		t.Fatalf("want module node with skipped=size, got %s %v", nodes[0].Type, nodes[0].Properties)
	}
}
