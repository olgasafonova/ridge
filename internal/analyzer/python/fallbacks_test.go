package python

import (
	"slices"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

// With no flask or fastapi import, @x.route is labelled Flask and any other
// verb FastAPI. A triple-quoted route loses all three quotes.
func TestAnalyze_RouteFrameworkWithoutImport(t *testing.T) {
	nodes, _ := analyzePy(t, pySource{"bare.py", `@app.route('/a')
def a():
    pass

@app.get("""/b""")
def b():
    pass
`})
	want := []endpoint{
		{route: "/a", method: "route", framework: "flask"},
		{route: "/b", method: "get", framework: "fastapi"},
	}
	if got := endpointSummaries(nodes); !slices.Equal(got, want) {
		t.Fatalf("endpoints = %+v, want %+v", got, want)
	}
}

// Django's attribute form (urls.path, urls.re_path) is recognized like the
// bare form; other attribute calls are not.
func TestAnalyze_DjangoAttributeCalls(t *testing.T) {
	nodes, _ := analyzePy(t, pySource{"urls.py", `from django import urls

urlpatterns = [urls.path('x/', view), urls.re_path('^y$', view), other.bar('z/')]
`})
	want := []endpoint{
		{route: "x/", method: "path", framework: "django"},
		{route: "^y$", method: "re_path", framework: "django"},
	}
	if got := endpointSummaries(nodes); !slices.Equal(got, want) {
		t.Fatalf("endpoints = %+v, want %+v", got, want)
	}
}

// Relative from-imports keep their leading dots in the dependency label.
func TestAnalyze_RelativeFromImports(t *testing.T) {
	_, edges := analyzePy(t, pySource{"rel.py", `from .models import User
from . import views
from ..pkg.sub import x
`})
	var got []string
	for _, e := range edges {
		if e.Type == model.EdgeDependency {
			got = append(got, e.Label)
		}
	}
	want := []string{".models", ".", "..pkg.sub"}
	if !slices.Equal(got, want) {
		t.Fatalf("dependency labels = %v, want %v", got, want)
	}
}

// String prefixes (r, b, f, u, in any case or pair) are not part of the route.
func TestAnalyze_PrefixedStringRoutes(t *testing.T) {
	nodes, _ := analyzePy(t, pySource{"urls.py", `urlpatterns = [re_path(r'^y$', view), path(Rb"raw/", view), path(f'/u/{id}', view)]
`})
	want := []endpoint{
		{route: "^y$", method: "re_path", framework: "django"},
		{route: "raw/", method: "path", framework: "django"},
		{route: "/u/{id}", method: "path", framework: "django"},
	}
	if got := endpointSummaries(nodes); !slices.Equal(got, want) {
		t.Fatalf("endpoints = %+v, want %+v", got, want)
	}
}
