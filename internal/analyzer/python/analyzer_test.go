package python

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

func writePyFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

// pySource is a file to analyze: its name and contents.
type pySource struct {
	name, src string
}

// analyzePy writes the source to a temporary directory and analyzes it,
// failing the test if the analyzer returns an error.
func analyzePy(t *testing.T, file pySource) ([]*model.Node, []*model.Edge) {
	t.Helper()
	nodes, edges, err := New().Analyze(writePyFile(t, t.TempDir(), file.name, file.src))
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	return nodes, edges
}

func nodeOfType(typ model.NodeType) func(*model.Node) bool {
	return func(n *model.Node) bool { return n.Type == typ }
}

func dependencyOn(label string) func(*model.Edge) bool {
	return func(e *model.Edge) bool { return e.Type == model.EdgeDependency && e.Label == label }
}

// endpoint is the route, method and framework of an endpoint node.
type endpoint struct {
	route, method, framework string
}

// endpointSummaries returns route, method and framework of each endpoint.
func endpointSummaries(nodes []*model.Node) []endpoint {
	var out []endpoint
	for _, n := range endpointsOf(nodes) {
		out = append(out, endpoint{n.Properties["route"], n.Properties["method"], n.Properties["framework"]})
	}
	return out
}

func TestAnalyze_BasicModule(t *testing.T) {
	nodes, edges := analyzePy(t, pySource{"app.py", `import os
import sys

def main():
    pass
`})

	isApp := func(n *model.Node) bool { return n.Type == model.NodeModule && n.Name == "app" }
	if !slices.ContainsFunc(nodes, isApp) {
		t.Fatal("expected to find module node 'app'")
	}
	if !slices.ContainsFunc(edges, dependencyOn("os")) {
		t.Fatal("expected dependency edge for os import")
	}
}

func TestAnalyze_FromImport(t *testing.T) {
	_, edges := analyzePy(t, pySource{"views.py", `from flask import Flask, render_template

app = Flask(__name__)
`})

	if !slices.ContainsFunc(edges, dependencyOn("flask")) {
		t.Fatal("expected dependency edge for flask import")
	}
}

func TestAnalyze_DetectsDatabase(t *testing.T) {
	nodes, edges := analyzePy(t, pySource{"db.py", `from sqlalchemy import create_engine

engine = create_engine("postgresql://localhost/mydb")
`})

	if !slices.ContainsFunc(nodes, nodeOfType(model.NodeDatabase)) {
		t.Fatal("expected database node from sqlalchemy import")
	}
	if !slices.ContainsFunc(edges, func(e *model.Edge) bool { return e.Type == model.EdgeReadWrite }) {
		t.Fatal("expected read_write edge to database")
	}
}

// Each infrastructure import produces a node of the matching type.
func TestAnalyze_DetectsInfrastructure(t *testing.T) {
	tests := []struct {
		file pySource
		want model.NodeType
	}{
		{pySource{"tasks.py", "from celery import Celery\n\napp = Celery('tasks')\n"}, model.NodeQueue},
		{pySource{"cache.py", "import redis\n\nr = redis.Redis()\n"}, model.NodeCache},
		{pySource{"client.py", "import requests\n\nresp = requests.get(\"https://api.example.com\")\n"}, model.NodeExternalAPI},
	}
	for _, tc := range tests {
		t.Run(tc.file.name, func(t *testing.T) {
			nodes, _ := analyzePy(t, tc.file)
			if !slices.ContainsFunc(nodes, nodeOfType(tc.want)) {
				t.Fatalf("expected %s node, got %v", tc.want, nodes)
			}
		})
	}
}

// A Flask or FastAPI route decorator produces an endpoint with its route,
// method and framework.
func TestAnalyze_RouteDecorators(t *testing.T) {
	tests := []struct {
		file pySource
		want endpoint
	}{
		{pySource{"routes.py", `from flask import Flask

app = Flask(__name__)

@app.route('/health')
def health():
    return {'status': 'ok'}
`}, endpoint{route: "/health", method: "route", framework: "flask"}},
		{pySource{"main.py", `from fastapi import FastAPI

app = FastAPI()

@app.get('/users')
async def get_users():
    return []
`}, endpoint{route: "/users", method: "get", framework: "fastapi"}},
	}
	for _, tc := range tests {
		t.Run(tc.want.framework, func(t *testing.T) {
			nodes, _ := analyzePy(t, tc.file)
			if got := endpointSummaries(nodes); !slices.Equal(got, []endpoint{tc.want}) {
				t.Fatalf("endpoints = %+v, want [%+v]", got, tc.want)
			}
		})
	}
}

func TestAnalyze_MultipleRoutes(t *testing.T) {
	nodes, _ := analyzePy(t, pySource{"api.py", `from fastapi import FastAPI

app = FastAPI()

@app.get('/users')
async def list_users():
    return []

@app.post('/users')
async def create_user():
    return {}

@app.delete('/users/{id}')
async def delete_user(id: int):
    return {}
`})

	if got := len(endpointsOf(nodes)); got != 3 {
		t.Fatalf("expected 3 endpoints, got %d", got)
	}
}

func TestAnalyze_InvalidFile(t *testing.T) {
	// tree-sitter recovers gracefully from parse errors; should not crash
	analyzePy(t, pySource{"bad.py", `}{}{not valid python at all {{{{`})
}

func TestExtensions(t *testing.T) {
	if exts := New().Extensions(); !slices.Equal(exts, []string{".py"}) {
		t.Fatalf("expected [.py], got %v", exts)
	}
}

func TestLanguage(t *testing.T) {
	if got := New().Language(); got != "python" {
		t.Fatalf("expected 'python', got %s", got)
	}
}

// TestAnalyze_OversizedFileSkipsParsing verifies that files past maxFileBytes
// return a stub module node with skipped=size and no edges. Prevents the
// 10 MiB-of-nested-parens DoS reproducer documented in beads-he5.
func TestAnalyze_OversizedFileSkipsParsing(t *testing.T) {
	nodes, edges := analyzePy(t, pySource{"huge.py", strings.Repeat(" ", maxFileBytes+1024)})

	if len(nodes) != 1 || len(edges) != 0 {
		t.Fatalf("want 1 stub node and 0 edges over cap, got %d nodes, %d edges", len(nodes), len(edges))
	}
	if nodes[0].Type != model.NodeModule || nodes[0].Properties["skipped"] != "size" {
		t.Fatalf("want module node with skipped=size, got %s %v", nodes[0].Type, nodes[0].Properties)
	}
}
