package rust

import (
	"slices"
	"testing"
)

// A leading-colon path and a self group both resolve to their crate prefix.
func TestAnalyze_UsePathShapes(t *testing.T) {
	_, edges, err := New().Analyze(writeRust(t, "u.rs", `use ::std::fmt;
use foo::{self};
`))
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	want := []string{"::std", "foo"}
	if got := edgeLabels(edges); !slices.Equal(got, want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
}

// The verb is the last path segment and the crate the first, so
// reqwest::Client::get counts as a GET from reqwest.
func TestAnalyze_HTTPCallVerbFromLastSegment(t *testing.T) {
	_, edges, err := New().Analyze(writeRust(t, "c.rs", `fn f() {
    hyper::post("http://h.example/x");
    reqwest::Client::get("https://k.example");
    reqwest::fetch("https://skip.example");
}
`))
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	want := []string{"POST http://h.example/x", "GET https://k.example"}
	if got := edgeLabels(edges); !slices.Equal(got, want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
}
