package golang

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

func writeGoFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

// goSource is a file to analyze: its name and contents.
type goSource struct {
	name, src string
}

// analyzeGo writes the source to a temporary directory and analyzes it,
// failing the test if the analyzer returns an error.
func analyzeGo(t *testing.T, file goSource) ([]*model.Node, []*model.Edge) {
	t.Helper()
	nodes, edges, err := New().Analyze(writeGoFile(t, t.TempDir(), file.name, file.src))
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	return nodes, edges
}

func nodeOfType(typ model.NodeType) func(*model.Node) bool {
	return func(n *model.Node) bool { return n.Type == typ }
}

func TestAnalyze_BasicPackage(t *testing.T) {
	nodes, edges := analyzeGo(t, goSource{"main.go", `package main

import "fmt"

func main() {
	fmt.Println("hello")
}
`})

	isMain := func(n *model.Node) bool { return n.Type == model.NodePackage && n.Name == "main" }
	if !slices.ContainsFunc(nodes, isMain) {
		t.Fatal("expected to find package node 'main'")
	}
	fmtDep := func(e *model.Edge) bool { return e.Type == model.EdgeDependency && e.Label == "fmt" }
	if !slices.ContainsFunc(edges, fmtDep) {
		t.Fatal("expected dependency edge for fmt import")
	}
}

func TestAnalyze_DetectsDatabase(t *testing.T) {
	nodes, edges := analyzeGo(t, goSource{"db.go", `package repo

import "database/sql"

var db *sql.DB
`})

	if !slices.ContainsFunc(nodes, nodeOfType(model.NodeDatabase)) {
		t.Fatal("expected database node from database/sql import")
	}
	if !slices.ContainsFunc(edges, func(e *model.Edge) bool { return e.Type == model.EdgeReadWrite }) {
		t.Fatal("expected read_write edge to database")
	}
}

func TestAnalyze_DetectsHTTPEndpoint(t *testing.T) {
	nodes, _ := analyzeGo(t, goSource{"server.go", `package main

import "net/http"

func main() {
	http.HandleFunc("/api/health", healthHandler)
}

func healthHandler(w http.ResponseWriter, r *http.Request) {}
`})

	var routes []string
	for _, n := range nodes {
		if n.Type == model.NodeEndpoint {
			routes = append(routes, n.Properties["route"])
		}
	}
	if !slices.Equal(routes, []string{"/api/health"}) {
		t.Fatalf("expected one endpoint for /api/health, got %v", routes)
	}
}

// Each infrastructure import produces a node of the matching type.
func TestAnalyze_DetectsInfrastructure(t *testing.T) {
	tests := []struct {
		file goSource
		want model.NodeType
	}{
		{goSource{"publisher.go", "package events\n\nimport \"github.com/streadway/amqp\"\n\nvar _ amqp.Channel\n"}, model.NodeQueue},
		{goSource{"cache.go", "package store\n\nimport \"github.com/go-redis/redis/v8\"\n\nvar _ redis.Client\n"}, model.NodeCache},
	}
	for _, tc := range tests {
		t.Run(tc.file.name, func(t *testing.T) {
			nodes, _ := analyzeGo(t, tc.file)
			if !slices.ContainsFunc(nodes, nodeOfType(tc.want)) {
				t.Fatalf("expected %s node, got %v", tc.want, nodes)
			}
		})
	}
}

func TestAnalyze_InvalidFile(t *testing.T) {
	path := writeGoFile(t, t.TempDir(), "bad.go", `not valid go`)
	if _, _, err := New().Analyze(path); err == nil {
		t.Fatal("expected error for invalid Go file")
	}
}

func TestExtensions(t *testing.T) {
	if exts := New().Extensions(); !slices.Equal(exts, []string{".go"}) {
		t.Fatalf("expected [.go], got %v", exts)
	}
}

func TestLanguage(t *testing.T) {
	if got := New().Language(); got != "go" {
		t.Fatalf("expected 'go', got %s", got)
	}
}
