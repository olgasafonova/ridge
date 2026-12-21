package tools

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/render"
)

// readbackFixtureGraph builds a graph with an endpoint, three packages that
// all import a hub, a leaf package with one edge, and a service that survives
// the container view while every package and endpoint is dropped there.
func readbackFixtureGraph() *model.ArchGraph {
	g := model.NewGraph("/fixture")
	nodes := []*model.Node{
		{ID: "ep", Name: "GET /orders", Type: model.NodeEndpoint},
		{ID: "pkg/orders", Name: "orders", Type: model.NodePackage},
		{ID: "pkg/billing", Name: "billing", Type: model.NodePackage},
		{ID: "pkg/report", Name: "report", Type: model.NodePackage},
		{ID: "pkg/hub", Name: "hub", Type: model.NodePackage},
		{ID: "pkg/leaf", Name: "leaf", Type: model.NodePackage},
		{ID: "svc", Name: "api", Type: model.NodeService},
	}
	for _, n := range nodes {
		g.AddNode(n)
	}
	edges := [][2]string{
		{"ep", "pkg/orders"}, {"ep", "pkg/billing"},
		{"pkg/orders", "pkg/hub"}, {"pkg/billing", "pkg/hub"}, {"pkg/report", "pkg/hub"},
		{"pkg/report", "pkg/leaf"},
	}
	for _, e := range edges {
		g.AddEdge(&model.Edge{Source: e[0], Target: e[1], Type: model.EdgeDependency, Confidence: 1})
	}
	return g
}

func componentOpts() render.Options {
	opts := render.DefaultOptions()
	opts.ViewLevel = render.ViewComponent
	return opts
}

func droppedReason(rb *DiagramReadback, id string) string {
	for _, d := range rb.Dropped {
		if d.ID == id {
			return d.Reason
		}
	}
	return ""
}

func keptIDs(rb *DiagramReadback) []string {
	ids := make([]string, 0, len(rb.Kept))
	for _, n := range rb.Kept {
		ids = append(ids, n.ID)
	}
	return ids
}

func TestReadback_PruneThresholdNamesHub(t *testing.T) {
	opts := componentOpts()
	opts.PruneThreshold = 0.5
	rb := buildReadback(readbackFixtureGraph(), opts, nil)
	if got := droppedReason(rb, "pkg/hub"); got != ReasonPruneThreshold {
		t.Errorf("hub reason = %q, want %q", got, ReasonPruneThreshold)
	}
	if rb.NodesTotal != 7 || rb.NodesKept != 6 {
		t.Errorf("totals = %d/%d, want 7 total, 6 kept", rb.NodesTotal, rb.NodesKept)
	}
}

func TestReadback_MinDegreeNamesLeaf(t *testing.T) {
	opts := componentOpts()
	opts.MinDegree = 2
	rb := buildReadback(readbackFixtureGraph(), opts, nil)
	if got := droppedReason(rb, "pkg/leaf"); got != ReasonMinDegree {
		t.Errorf("leaf reason = %q, want %q", got, ReasonMinDegree)
	}
	if got := droppedReason(rb, "pkg/hub"); got != "" {
		t.Errorf("hub dropped with %q, want kept", got)
	}
}

func TestReadback_ViewLevelDropsPackages(t *testing.T) {
	opts := render.DefaultOptions()
	opts.ViewLevel = render.ViewContainer
	rb := buildReadback(readbackFixtureGraph(), opts, nil)
	if got := droppedReason(rb, "pkg/orders"); got != ReasonViewLevel {
		t.Errorf("orders reason = %q, want %q", got, ReasonViewLevel)
	}
	if got := keptIDs(rb); !slices.Equal(got, []string{"svc"}) {
		t.Errorf("kept = %v, want only svc", got)
	}
}

func TestReadback_SelectReturnsOneNodeWithNeighbors(t *testing.T) {
	rb := buildReadback(readbackFixtureGraph(), componentOpts(), []string{"BILLING"})
	if len(rb.Kept) != 1 {
		t.Fatalf("kept = %+v, want only billing", rb.Kept)
	}
	want := ReadbackNode{ID: "pkg/billing", Name: "billing", Type: "package", In: []string{"GET /orders"}, Out: []string{"hub"}}
	if got := rb.Kept[0]; !reflect.DeepEqual(got, want) {
		t.Errorf("billing = %+v, want %+v", got, want)
	}
	if len(rb.Dropped) != 0 {
		t.Errorf("dropped = %+v, want none", rb.Dropped)
	}
}

func TestReadback_EndpointIsEntryPoint(t *testing.T) {
	rb := buildReadback(readbackFixtureGraph(), componentOpts(), nil)
	if len(rb.EntryPoints) != 1 || rb.EntryPoints[0].ID != "ep" {
		t.Fatalf("entry points = %+v, want only ep", rb.EntryPoints)
	}
	want := []string{"billing", "hub", "orders"}
	if got := rb.EntryPoints[0].Reaches; !slices.Equal(got, want) {
		t.Errorf("ep reaches %v, want %v", got, want)
	}
}

func TestReadback_NoEndpointFallsBackToRoots(t *testing.T) {
	g := model.NewGraph("/fixture")
	g.AddNode(&model.Node{ID: "a", Name: "a", Type: model.NodePackage})
	g.AddNode(&model.Node{ID: "b", Name: "b", Type: model.NodePackage})
	g.AddEdge(&model.Edge{Source: "a", Target: "b", Type: model.EdgeDependency, Confidence: 1})
	rb := buildReadback(g, componentOpts(), nil)
	if len(rb.EntryPoints) != 1 || rb.EntryPoints[0].ID != "a" {
		t.Errorf("entry points = %+v, want only a", rb.EntryPoints)
	}
}

func TestReadback_CapsKeptList(t *testing.T) {
	g := model.NewGraph("/fixture")
	for i := range readbackNodeCap + 5 {
		id := string(rune('a'+i%26)) + string(rune('a'+i/26))
		g.AddNode(&model.Node{ID: id, Name: id, Type: model.NodePackage})
	}
	rb := buildReadback(g, componentOpts(), nil)
	if len(rb.Kept) != readbackNodeCap || rb.NodesKept != readbackNodeCap+5 {
		t.Errorf("kept list %d of %d, want %d of %d", len(rb.Kept), rb.NodesKept, readbackNodeCap, readbackNodeCap+5)
	}
	if len(rb.Notes) == 0 {
		t.Error("want a note on the capped kept list")
	}
}

// fanGraph builds root -> m00..m59 -> hub, so root's out list, hub's in list
// and root's reach list all run past readbackReachCap.
func fanGraph() *model.ArchGraph {
	g := model.NewGraph("/fixture")
	g.AddNode(&model.Node{ID: "root", Name: "root", Type: model.NodePackage})
	g.AddNode(&model.Node{ID: "hub", Name: "hub", Type: model.NodePackage})
	for i := range readbackReachCap + 10 {
		id := fmt.Sprintf("m%02d", i)
		g.AddNode(&model.Node{ID: id, Name: id, Type: model.NodePackage})
		g.AddEdge(&model.Edge{Source: "root", Target: id, Type: model.EdgeDependency, Confidence: 1})
		g.AddEdge(&model.Edge{Source: id, Target: "hub", Type: model.EdgeDependency, Confidence: 1})
	}
	return g
}

func TestReadback_CutNeighbourListsCarryTotals(t *testing.T) {
	rb := buildReadback(fanGraph(), componentOpts(), []string{"root", "hub", "m00"})
	byID := map[string]ReadbackNode{}
	for _, n := range rb.Kept {
		byID[n.ID] = n
	}
	fan := readbackReachCap + 10
	checks := []struct {
		label     string
		listLen   int
		total     int
		wantTotal int
	}{
		{"root out", len(byID["root"].Out), byID["root"].OutTotal, fan},
		{"hub in", len(byID["hub"].In), byID["hub"].InTotal, fan},
		{"m00 in (not cut)", len(byID["m00"].In), byID["m00"].InTotal, 0},
	}
	for _, c := range checks {
		if c.total != c.wantTotal || c.listLen > readbackReachCap {
			t.Errorf("%s: %d names, total %d; want at most %d names, total %d", c.label, c.listLen, c.total, readbackReachCap, c.wantTotal)
		}
	}
}

func TestReadback_CutReachListCarriesTotal(t *testing.T) {
	rb := buildReadback(fanGraph(), componentOpts(), nil)
	if len(rb.EntryPoints) != 1 || rb.EntryPoints[0].ID != "root" {
		t.Fatalf("entry points = %+v, want only root", rb.EntryPoints)
	}
	ep := rb.EntryPoints[0]
	if want := readbackReachCap + 11; len(ep.Reaches) != readbackReachCap || ep.ReachesTotal != want {
		t.Errorf("root reaches %d names, total %d; want %d names, total %d", len(ep.Reaches), ep.ReachesTotal, readbackReachCap, want)
	}
}

// shortcutGraph has a -> b -> c plus the shortcut a -> c that the path implies.
func shortcutGraph() *model.ArchGraph {
	g := model.NewGraph("/fixture")
	for _, id := range []string{"a", "b", "c"} {
		g.AddNode(&model.Node{ID: id, Name: id, Type: model.NodePackage})
	}
	for _, e := range [][2]string{{"a", "b"}, {"b", "c"}, {"a", "c"}} {
		g.AddEdge(&model.Edge{Source: e[0], Target: e[1], Type: model.EdgeDependency, Confidence: 1})
	}
	return g
}

func TestReadback_EdgesFollowTheDrawnArrows(t *testing.T) {
	cases := []struct {
		format    render.Format
		wantOut   []string
		wantEdges int
	}{
		{render.FormatMermaid, []string{"b"}, 2},
		{render.FormatJSON, []string{"b", "c"}, 3},
	}
	for _, c := range cases {
		opts := componentOpts()
		opts.Format = c.format
		rb := buildReadback(shortcutGraph(), opts, []string{"a"})
		if len(rb.Kept) == 0 {
			t.Fatalf("%s: a not kept", c.format)
		}
		if got := rb.Kept[0].Out; !slices.Equal(got, c.wantOut) || rb.EdgesKept != c.wantEdges {
			t.Errorf("%s: a out %v, %d edges; want %v, %d edges", c.format, got, rb.EdgesKept, c.wantOut, c.wantEdges)
		}
	}
}
