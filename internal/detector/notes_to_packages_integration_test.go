package detector_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olgasafonova/ridge/internal/analyzer/golang"
	"github.com/olgasafonova/ridge/internal/analyzer/markdown"
	"github.com/olgasafonova/ridge/internal/detector"
	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// TestLinkNotesToPackages_ThisRepo runs the cross-substrate spike against the
// project root, satisfying the bead acceptance criterion "test on this repo's
// own README ↔ internal/ tree." Emits the discovered Note→Package edges via
// t.Log so the test doubles as the spike's findings record.
func TestLinkNotesToPackages_ThisRepo(t *testing.T) {
	root := projectRoot(t)
	if root == "" {
		t.Skip("could not locate project root (no go.mod found)")
	}

	graph := scanThisRepo(t, root)

	added := detector.LinkNotesToPackages(graph)
	t.Logf("cross-substrate edges added: %d", added)

	documents := documentsEdges(graph)
	for _, e := range documents {
		t.Logf("  %s -> %s (confidence %.2f)", e.Source, e.Target, e.Confidence)
	}

	// Validate the spike actually finds something. This repo's CLAUDE.md
	// references many internal/* packages in code spans; if we get zero
	// matches, the heuristic is broken.
	if added < 3 {
		t.Errorf("expected at least 3 cross-substrate edges in this repo, got %d", added)
	}

	// Sanity check: at least one edge should target an internal/ Go package.
	if !anyTargetsInternalPackage(graph, documents) {
		t.Errorf("no Note→internal/* package edge found; CLAUDE.md should produce several")
	}
}

// scanThisRepo scans root with the Go and markdown analyzers.
func scanThisRepo(t *testing.T, root string) *model.ArchGraph {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := scanner.New(logger, golang.New(), markdown.New())

	res, err := s.ScanWithOptions(context.Background(), root, scanner.ScanOptions{
		Timeout:  60 * time.Second,
		SkipDirs: []string{".git", ".beads", "node_modules", "vendor"},
	})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	return res.Graph
}

// documentsEdges returns the note-to-package edges LinkNotesToPackages adds.
func documentsEdges(g *model.ArchGraph) []*model.Edge {
	var out []*model.Edge
	for _, e := range g.Edges() {
		if e.Label == "documents" {
			out = append(out, e)
		}
	}
	return out
}

// anyTargetsInternalPackage reports whether one of edges points at a Go
// package below an internal/ folder.
func anyTargetsInternalPackage(g *model.ArchGraph, edges []*model.Edge) bool {
	for _, e := range edges {
		target := lookupNode(g, e.Target)
		if target == nil || target.Type != model.NodePackage {
			continue
		}
		if containsPath(target.Path, "internal") {
			return true
		}
	}
	return false
}

func projectRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for range 6 {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
	return ""
}

func lookupNode(g *model.ArchGraph, id string) *model.Node {
	for _, n := range g.Nodes() {
		if n.ID == id {
			return n
		}
	}
	return nil
}

func containsPath(p, segment string) bool {
	cleaned := filepath.Clean(p)
	sep := string(filepath.Separator)
	return strings.Contains(cleaned, sep+segment+sep) || strings.HasSuffix(cleaned, sep+segment)
}
