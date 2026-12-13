package rust

import (
	"slices"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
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

// A top-level use list imports each of its items; an alias imports its path;
// a glob imports the module it opens.
func TestAnalyze_UseListAliasAndGlob(t *testing.T) {
	nodes, edges, err := New().Analyze(writeRust(t, "l.rs", `use {sqlx::PgPool, redis};
use crate::a::b as c;
use foo::bar::*;
use axum as web;
use top::{inner::Thing as T, glob::*};
`))
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	var deps []string
	for _, e := range edges {
		if e.Type == model.EdgeDependency {
			deps = append(deps, e.Label)
		}
	}
	want := []string{"sqlx", "redis", "crate::a", "foo::bar", "axum", "top"}
	if !slices.Equal(deps, want) {
		t.Fatalf("dependency labels = %v, want %v", deps, want)
	}
	for _, typ := range []model.NodeType{model.NodeDatabase, model.NodeCache} {
		if !hasNodeOfType(nodes, typ) {
			t.Errorf("expected a %s node from the use list", typ)
		}
	}
}

// An aliased framework import still names the framework on its routes.
func TestAnalyze_AliasedFrameworkImport(t *testing.T) {
	nodes, _, err := New().Analyze(writeRust(t, "a.rs", `use actix_web as web;

#[get("/a")]
async fn a() {}
`))
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	ep := findNodeOfType(nodes, model.NodeEndpoint)
	if ep == nil || ep.Properties["framework"] != "actix-web" {
		t.Fatalf("endpoint = %+v, want framework actix-web", ep)
	}
}
