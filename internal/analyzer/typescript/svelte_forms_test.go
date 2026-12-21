package typescript

import (
	"path/filepath"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

func TestParseFormAction(t *testing.T) {
	type formAction struct {
		path, name string
		ok         bool
	}
	tests := []struct {
		value string
		want  formAction
	}{
		{"?/assign", formAction{"", "assign", true}},
		{"?/revise&tab=rules", formAction{"", "revise", true}},
		{"/login?/reset", formAction{"/login", "reset", true}},
		{"/cases/42?/set-priority", formAction{"/cases/42", "set-priority", true}},
		{"/dashboard", formAction{}},        // a page, not a form action
		{"?/{name}", formAction{}},          // built at run time
		{"edit?/save", formAction{}},        // relative to the current URL
		{"//evil.example?/x", formAction{}}, // another origin
		{"?/", formAction{}},
		{"?/9lives", formAction{}},
	}
	for _, tt := range tests {
		var got formAction
		got.path, got.name, got.ok = parseFormAction(tt.value)
		if !got.ok {
			got = formAction{} // a value that is no form action carries no path or name
		}
		if got != tt.want {
			t.Errorf("parseFormAction(%q) = %q, %q, %v; want %q, %q, %v", tt.value, got.path, got.name, got.ok, tt.want.path, tt.want.name, tt.want.ok)
		}
	}
}

func TestAnalyzeRooted_SvelteFormActions(t *testing.T) {
	root := writeTree(t, map[string]string{
		"src/lib/CaseBar.svelte": "<script lang=\"ts\">\n" +
			"\tconst hint = ' action=\"?/inScript\"';\n" +
			"</script>\n" +
			"<form method=\"POST\" action=\"?/assign\" use:enhance>\n" +
			"\t<button formaction='?/review'>Review</button>\n" +
			"\t<button formaction=\"?/review\">Again</button>\n" +
			"</form>\n" +
			"<form method=\"POST\"\n" +
			"\taction=\"/login?/reset\">\n" +
			"</form>\n" +
			"<form method=\"GET\" action=\"/dashboard\"></form>\n" +
			"<form action={dynamic}></form>\n" +
			"<div data-action=\"?/notAnAttribute\"></div>\n",
	})
	_, edges, err := New().AnalyzeRooted(root, filepath.Join(root, "src", "lib", "CaseBar.svelte"))
	if err != nil {
		t.Fatalf("AnalyzeRooted failed: %v", err)
	}

	lines := apiCallLines(t, edges, "mod:src/lib/CaseBar.svelte")
	requireActionLines(t, lines, map[string]string{
		"action:?/assign":      "4",
		"action:?/review":      "5", // named twice, one edge, first line
		"action:/login?/reset": "9",
	})
}

// apiCallLines maps each API-call edge's target to its line, and reports an
// edge that starts anywhere other than source.
func apiCallLines(t *testing.T, edges []*model.Edge, source string) map[string]string {
	t.Helper()
	lines := make(map[string]string)
	for _, e := range edges {
		if e.Type != model.EdgeAPICall {
			continue
		}
		if e.Source != source {
			t.Errorf("edge source = %q", e.Source)
		}
		lines[e.Target] = e.Properties["line"]
	}
	return lines
}

// requireActionLines fails unless lines holds exactly the want target-to-line map.
func requireActionLines(t *testing.T, lines, want map[string]string) {
	t.Helper()
	if len(lines) != len(want) {
		t.Fatalf("form action edges = %v, want %v", lines, want)
	}
	for target, line := range want {
		if lines[target] != line {
			t.Errorf("%s on line %q, want %q", target, lines[target], line)
		}
	}
}

func TestSvelteFormActionEdges_ExpressionsAndDefaultAction(t *testing.T) {
	src := "<script>\n" +
		"\tconst f = '<form method=\"POST\">';\n" +
		"</script>\n" +
		"<form method=\"POST\" action={pinned ? '?/unpin' : \"?/pin\"}></form>\n" +
		"<form method=post use:enhance></form>\n" +
		"<form method=\"POST\" action={'/cases?/close'}></form>\n" +
		"<form method=\"POST\" action={`?/${name}`}></form>\n" +
		"<form method=\"POST\" action={'?/' + name}></form>\n" +
		"<form method=\"POST\" action={target}></form>\n" +
		"<form method=\"GET\"></form>\n" +
		"<form></form>\n" +
		"<form method=\"POST\" use:enhance>\n</form>\n"
	lines := make(map[string]string)
	for _, e := range svelteFormActionEdges([]byte(src), "mod:x") {
		lines[e.Target] = e.Properties["line"]
	}
	requireActionLines(t, lines, map[string]string{
		"action:?/unpin":       "4",
		"action:?/pin":         "4",
		"action:?/default":     "5", // first POST form without an action
		"action:/cases?/close": "6",
	})
}

// A component that sets formaction may submit its action-less form to named
// actions only, so it gets no default-action edge.
func TestSvelteFormActionEdges_FormactionSuppressesDefault(t *testing.T) {
	src := "<form id=\"row-1\" method=\"POST\"></form>\n" +
		"<button form=\"row-1\" formaction={busy ? '?/wait' : 'elsewhere'}>Go</button>\n"
	var targets []string
	for _, e := range svelteFormActionEdges([]byte(src), "mod:x") {
		targets = append(targets, e.Target)
	}
	if !equalStrings(targets, []string{"action:?/wait"}) {
		t.Fatalf("targets = %v, want only action:?/wait", targets)
	}
}

func TestSvelteFormActionEdges_NoMarkup(t *testing.T) {
	for _, src := range []string{"", "<script>\nconst a = 'action=\"?/x\"';\n</script>\n", "<p>action</p>"} {
		if edges := svelteFormActionEdges([]byte(src), "mod:x"); len(edges) != 0 {
			t.Errorf("svelteFormActionEdges(%q) = %d edges, want none", src, len(edges))
		}
	}
}
