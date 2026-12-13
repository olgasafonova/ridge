package drift

import (
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

// diffEntry builds a DiffEntry whose Detail is derived from the subject.
func diffEntry(ct model.DiffChangeType, category, subject string) model.DiffEntry {
	return model.DiffEntry{ChangeType: ct, Category: category, Subject: subject, Detail: "d " + subject}
}

// TestNarrate_Golden pins the full narrative for the paths the other tests
// only probe with Contains: edge-only diffs, modified-only diffs, three or
// more node types, unknown type prefixes, IDs without a colon, and a diff
// with nothing but validation entries.
func TestNarrate_Golden(t *testing.T) {
	tests := []struct {
		name    string
		changes []model.DiffEntry
		want    string
	}{
		{
			"one edge added",
			[]model.DiffEntry{diffEntry(model.ChangeAdded, "edge", "a->b")},
			"Between v1 and v2, 1 dependency edge changed. Added 1 new dependency edge.",
		},
		{
			"two edges removed",
			[]model.DiffEntry{diffEntry(model.ChangeRemoved, "edge", "a->b"), diffEntry(model.ChangeRemoved, "edge", "b->c")},
			"Between v1 and v2, 2 dependency edges changed. Removed 2 dependency edges.",
		},
		{
			"edges both ways",
			[]model.DiffEntry{diffEntry(model.ChangeAdded, "edge", "a->b"), diffEntry(model.ChangeRemoved, "edge", "b->c")},
			"Between v1 and v2, 2 dependency edges changed. Dependency edges shifted: 1 added and 1 removed.",
		},
		{
			"one modified",
			[]model.DiffEntry{diffEntry(model.ChangeModified, "node", "pkg:a")},
			"Between v1 and v2, 1 component modified in place.",
		},
		{
			"mixed node types",
			[]model.DiffEntry{
				diffEntry(model.ChangeAdded, "node", "pkg:a"),
				diffEntry(model.ChangeAdded, "node", "db:b"),
				diffEntry(model.ChangeAdded, "node", "weird:c"),
				diffEntry(model.ChangeAdded, "node", "plain"),
				diffEntry(model.ChangeAdded, "edge", "x->y"),
			},
			"Between v1 and v2, 4 components added, 1 dependency edge changed. " +
				"Added 1 database (b), 1 node (plain), 1 package (a), and 1 node (c). Added 1 new dependency edge.",
		},
		{
			"validation only",
			[]model.DiffEntry{diffEntry(model.ChangeAdded, "validation", "cycle")},
			"Between v1 and v2, structural changes detected. Validation: d cycle.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Narrate(&model.DiffReport{BaseRef: "v1", CompareRef: "v2", Changes: tt.changes})
			if got != tt.want {
				t.Errorf("Narrate:\n got:  %q\n want: %q", got, tt.want)
			}
		})
	}
}
