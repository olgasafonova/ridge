package tools

import (
	"fmt"
	"slices"
	"strings"

	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/render"
)

// Drop reasons reported in DroppedNode.Reason, one per arch_generate option
// that can remove a node from the diagram.
const (
	ReasonViewLevel      = "view_level"
	ReasonPruneThreshold = "prune_threshold"
	ReasonMinDegree      = "min_degree"
)

// readbackNodeCap bounds the kept and dropped lists, and readbackReachCap the
// entry-point list and each neighbour or reach list, so the readback stays
// well inside the output budget on a large graph.
const (
	readbackNodeCap  = 200
	readbackReachCap = 50
)

// DiagramReadback describes what an arch_generate diagram shows and what it
// left out, built from the graph rather than the diagram text so a max_chars
// cut does not change it.
type DiagramReadback struct {
	NodesTotal  int            `json:"nodes_total"`
	NodesKept   int            `json:"nodes_kept"`
	EdgesKept   int            `json:"edges_kept"`
	Kept        []ReadbackNode `json:"kept,omitempty"`
	Dropped     []DroppedNode  `json:"dropped,omitempty"`
	EntryPoints []EntryPoint   `json:"entry_points,omitempty"`
	Notes       []string       `json:"notes,omitempty"`
}

// ReadbackNode is a node in the diagram with the names of the nodes on its
// incoming and outgoing edges.
// InTotal and OutTotal are set only when In or Out was cut at
// readbackReachCap, and give the full count.
type ReadbackNode struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	In       []string `json:"in,omitempty"`
	InTotal  int      `json:"in_total,omitempty"`
	Out      []string `json:"out,omitempty"`
	OutTotal int      `json:"out_total,omitempty"`
}

// DroppedNode is a node left out of the diagram and the option that dropped it.
type DroppedNode struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

// EntryPoint is a kept node where a request or call starts, with the names of
// the kept nodes it reaches over kept edges. ReachesTotal is set only when
// Reaches was cut at readbackReachCap, and gives the full count.
type EntryPoint struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Reaches      []string `json:"reaches,omitempty"`
	ReachesTotal int      `json:"reaches_total,omitempty"`
}

// buildReadback replays the render filters on graph, records which nodes each
// one dropped, and describes the nodes that remain. sel narrows the kept and
// dropped lists to nodes whose ID or name contains one of its terms.
func buildReadback(graph *model.ArchGraph, opts render.Options, sel []string) *DiagramReadback {
	vg, dropped := replayFilters(graph, opts)
	match := newSelector(sel)
	rb := &DiagramReadback{
		NodesTotal: graph.NodeCount(),
		NodesKept:  len(vg.Nodes),
		EdgesKept:  len(vg.Edges),
	}
	rb.Kept = capNodes(rb, keptNodes(vg, match), "kept")
	rb.Dropped = capNodes(rb, filterDropped(dropped, match), "dropped")
	rb.EntryPoints = capNodes(rb, entryPoints(vg), "entry_points")
	return rb
}

// replayFilters runs the steps of render.PrepareGraph one at a time and
// returns the visible graph plus every node removed, tagged with the step.
// When the format's renderer drops edges a longer path implies, the returned
// graph drops them too, so the readback's edges match the drawn arrows.
func replayFilters(graph *model.ArchGraph, opts render.Options) (*render.VisibleGraph, []DroppedNode) {
	vg, dropped := replayNodeFilters(graph, opts)
	if render.ReducesEdges(opts) {
		vg.TransitiveReduce()
	}
	return vg, dropped
}

func replayNodeFilters(graph *model.ArchGraph, opts render.Options) (*render.VisibleGraph, []DroppedNode) {
	vg := render.FilterGraph(graph, opts.ViewLevel)
	dropped := missingNodes(graph.Nodes(), vg.IDs, ReasonViewLevel)

	before := slices.Clone(vg.Nodes)
	render.PruneSuperNodes(vg, opts.PruneThreshold)
	dropped = append(dropped, missingNodes(before, vg.IDs, ReasonPruneThreshold)...)

	before = slices.Clone(vg.Nodes)
	render.KeepHighDegree(vg, opts.MinDegree)
	dropped = append(dropped, missingNodes(before, vg.IDs, ReasonMinDegree)...)
	return vg, dropped
}

// missingNodes returns the nodes absent from ids, tagged with reason.
func missingNodes(nodes []*model.Node, ids map[string]bool, reason string) []DroppedNode {
	var out []DroppedNode
	for _, n := range nodes {
		if !ids[n.ID] {
			out = append(out, DroppedNode{ID: n.ID, Name: n.Name, Type: string(n.Type), Reason: reason})
		}
	}
	return out
}

// selector holds lowercased select terms; empty matches every node.
type selector []string

func newSelector(terms []string) selector {
	sel := make(selector, 0, len(terms))
	for _, term := range terms {
		if term = strings.ToLower(strings.TrimSpace(term)); term != "" {
			sel = append(sel, term)
		}
	}
	return sel
}

func (s selector) matches(id, name string) bool {
	if len(s) == 0 {
		return true
	}
	id, name = strings.ToLower(id), strings.ToLower(name)
	return slices.ContainsFunc(s, func(term string) bool {
		return strings.Contains(id, term) || strings.Contains(name, term)
	})
}

func filterDropped(dropped []DroppedNode, match selector) []DroppedNode {
	return slices.DeleteFunc(dropped, func(d DroppedNode) bool { return !match.matches(d.ID, d.Name) })
}

// adjacency maps node ID to the sorted, unique IDs on its edges in one direction.
type adjacency map[string][]string

func buildAdjacency(edges []*model.Edge) (in, out adjacency) {
	in, out = adjacency{}, adjacency{}
	for _, e := range edges {
		out[e.Source] = append(out[e.Source], e.Target)
		in[e.Target] = append(in[e.Target], e.Source)
	}
	return in, out
}

// names turns IDs into sorted, unique display names, capped at
// readbackReachCap. total is the uncut count when the list was cut, else 0,
// so it fills an omitempty *_total field only when there is more to see.
func names(ids []string, nameOf map[string]string) (list []string, total int) {
	list = make([]string, 0, len(ids))
	for _, id := range ids {
		list = append(list, nameOf[id])
	}
	slices.Sort(list)
	list = slices.Compact(list)
	if len(list) > readbackReachCap {
		return list[:readbackReachCap], len(list)
	}
	return list, 0
}

func keptNodes(vg *render.VisibleGraph, match selector) []ReadbackNode {
	in, out := buildAdjacency(vg.Edges)
	var kept []ReadbackNode
	for _, n := range vg.Nodes {
		if !match.matches(n.ID, n.Name) {
			continue
		}
		node := ReadbackNode{ID: n.ID, Name: n.Name, Type: string(n.Type)}
		node.In, node.InTotal = names(in[n.ID], vg.Names)
		node.Out, node.OutTotal = names(out[n.ID], vg.Names)
		kept = append(kept, node)
	}
	return kept
}

// entryPoints returns kept endpoint nodes, or kept nodes with no incoming
// edge when the diagram holds no endpoint, each with what it reaches.
func entryPoints(vg *render.VisibleGraph) []EntryPoint {
	in, out := buildAdjacency(vg.Edges)
	starts := slices.DeleteFunc(slices.Clone(vg.Nodes), func(n *model.Node) bool { return n.Type != model.NodeEndpoint })
	if len(starts) == 0 {
		starts = slices.DeleteFunc(slices.Clone(vg.Nodes), func(n *model.Node) bool { return len(in[n.ID]) > 0 })
	}
	eps := make([]EntryPoint, 0, len(starts))
	for _, n := range starts {
		ep := EntryPoint{ID: n.ID, Name: n.Name}
		ep.Reaches, ep.ReachesTotal = names(reachable(out, n.ID), vg.Names)
		eps = append(eps, ep)
	}
	return eps
}

// reachable returns the IDs reachable from start over out, start excluded.
func reachable(out adjacency, start string) []string {
	seen := map[string]bool{start: true}
	queue := []string{start}
	var found []string
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, next := range out[curr] {
			if !seen[next] {
				seen[next] = true
				found = append(found, next)
				queue = append(queue, next)
			}
		}
	}
	return found
}

// capNodes cuts list to its cap and records a note when it does.
func capNodes[T any](rb *DiagramReadback, list []T, field string) []T {
	limit := readbackNodeCap
	if field == "entry_points" {
		limit = readbackReachCap
	}
	if len(list) <= limit {
		return list
	}
	rb.Notes = append(rb.Notes, fmt.Sprintf(
		"%s lists %d of %d nodes; pass select with node names to see the rest.",
		field, limit, len(list)))
	return list[:limit]
}
