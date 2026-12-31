package tools

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/olgasafonova/ridge/internal/drift"
)

// These tests call the tools through a session, because the SDK checks the
// arguments against the input schema before a handler runs. The schema used to
// require path, so a call with only a repo alias never reached the handler.

// callOverWire calls a tool and returns the error text a client gets, or "".
func callOverWire(t *testing.T, session *mcp.ClientSession, tool string, args map[string]any) string {
	t.Helper()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: %v", tool, err)
	}
	if !res.IsError {
		return ""
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s failed without an error text: %+v", tool, res.Content)
	}
	return text.Text
}

// toolsWithRepo names every tool that takes a repo alias, read from the tool
// list a client gets, so a new tool is covered without a change here.
func toolsWithRepo(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()
	res, err := session.ListTools(t.Context(), nil)
	failOn(t, err)
	var names []string
	for _, tool := range res.Tools {
		raw, err := json.Marshal(tool.InputSchema)
		failOn(t, err)
		var schema struct{ Properties map[string]any }
		failOn(t, json.Unmarshal(raw, &schema))
		if _, ok := schema.Properties["repo"]; ok {
			names = append(names, tool.Name)
		}
	}
	if len(names) < 16 {
		t.Fatalf("16 tools had a repo parameter on 31-12-2026, now only %v", names)
	}
	return names
}

// aliasedRepo registers a repo with two commits and a saved snapshot as "five".
// It returns a session, and the arguments some tools need besides the repo.
func aliasedRepo(t *testing.T) (*mcp.ClientSession, map[string]map[string]any) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	repo := repoGrowingToSixPackages(t)
	snapshot := filepath.Join(repo, "baseline.json")
	_, err := drift.Save(renderFixtureGraph(), snapshot, "baseline", nil)
	failOn(t, err)

	session := connectForSchemas(t)
	if text := callOverWire(t, session, "arch_registry_add", map[string]any{"path": repo, "alias": "five"}); text != "" {
		t.Fatal(text)
	}
	return session, map[string]map[string]any{
		"arch_blast_radius":  {"target": "pkg0"},
		"arch_diff":          {"snapshot_file": snapshot},
		"arch_drift":         {"base_ref": "HEAD"},
		"arch_drift_explain": {"base_ref": "HEAD"},
	}
}

func TestRepoAlias_IsEnoughForEveryTool(t *testing.T) {
	session, needed := aliasedRepo(t)
	for _, tool := range toolsWithRepo(t, session) {
		t.Run(tool, func(t *testing.T) {
			args := map[string]any{"repo": "five"}
			maps.Copy(args, needed[tool])
			if text := callOverWire(t, session, tool, args); text != "" {
				t.Errorf("a call with only the alias failed: %s", text)
			}
		})
	}
}

// The schema no longer asks for a path, so the handler has to refuse a call
// that names no codebase at all.
func TestRepoAlias_NeitherPathNorRepoIsRefused(t *testing.T) {
	session, needed := aliasedRepo(t)
	for _, tool := range toolsWithRepo(t, session) {
		t.Run(tool, func(t *testing.T) {
			text := callOverWire(t, session, tool, needed[tool])
			if !strings.Contains(text, "either path or repo is required") {
				t.Errorf("want the error to say what is missing, got %q", text)
			}
		})
	}
}

func TestArchScan_PathsAloneAreEnough(t *testing.T) {
	session := connectForSchemas(t)
	args := map[string]any{"paths": []string{writeFivePackages(t)}}
	if text := callOverWire(t, session, "arch_scan", args); text != "" {
		t.Errorf("a call with only paths failed: %s", text)
	}
}
