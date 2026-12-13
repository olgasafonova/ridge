package typescript

import "testing"

// Pins behaviour the Code Health refactor of aliases.go must keep: the array
// form of "extends" (later entries win), a published config that is not
// followed, and wildcard patterns whose prefix and suffix would overlap.
func TestAliases_TSConfigExtendsArray(t *testing.T) {
	root := writeTree(t, map[string]string{
		"tsconfig.json": `{"extends": ["@scope/published", "./first.json", "./second"]}`,
		"first.json":    `{"compilerOptions": {"paths": {"~/*": ["first/*"]}}}`,
		"second.json":   `{"compilerOptions": {"paths": {"~/*": ["second/*"]}}}`,
		"src/main.ts":   "import { a } from '~/a';\n",
		"first/a.ts":    "export const a = 1;\n",
		"second/a.ts":   "export const a = 2;\n",
	})
	got := targetsOf(t, New(), root, "src/main.ts")
	requireTargets(t, got, "mod:second/a")
	if got["mod:first/a"] {
		t.Errorf("the later extends entry must win, got %v", got)
	}
}

func TestMatchAlias(t *testing.T) {
	tests := []struct {
		pattern, spec, wantStar string
		wantOK                  bool
	}{
		{"@app/*", "@app/a/b", "a/b", true},
		{"@app/*", "@other/a", "", false},
		{"@config", "@config", "", true},
		{"@config", "@config/x", "", false},
		{"#lib/*.ts", "#lib/trace.ts", "trace", true},
		{"#lib/*.ts", "#lib/trace.js", "", false},
		{"ab*ba", "aba", "", false}, // prefix and suffix would overlap
		{"ab*ba", "abba", "", true},
	}
	for _, tc := range tests {
		star, ok := aliasRule{pattern: tc.pattern}.match(importSpec(tc.spec))
		if ok != tc.wantOK || star != tc.wantStar {
			t.Errorf("match(%q, %q) = (%q, %v), want (%q, %v)", tc.pattern, tc.spec, star, ok, tc.wantStar, tc.wantOK)
		}
	}
}
