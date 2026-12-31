package httpapi

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestOpenAPIReadRouteCoverage keeps docs/openapi.yaml in lockstep with the
// read-only routes registered in server.go. It parses the readRoutes literal
// with go/parser (so the route list can keep living in server.go without a
// second hand-maintained list) and compares it with the GET paths under
// /api/websites in the OpenAPI document.
func TestOpenAPIReadRouteCoverage(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	pkgDir := filepath.Dir(thisFile)
	registered := readRoutesFromSource(t, filepath.Join(pkgDir, "server.go"))
	specPaths := openAPIGetPaths(t, filepath.Join(pkgDir, "..", "..", "docs", "openapi.yaml"))

	var specRead []string
	for path, methods := range specPaths {
		if len(methods) != 1 || !methods["get"] {
			t.Errorf("path %s: the read-only contract must only declare GET, got %v", path, methods)
		}
		switch {
		case strings.HasPrefix(path, "/api/websites"):
			specRead = append(specRead, strings.TrimPrefix(path, "/api"))
		case path == "/badge/{websiteID}.svg":
		default:
			t.Errorf("unexpected path %s in the read-only contract; admin/auth/settings/token/share routes must not be documented", path)
		}
	}
	if _, ok := specPaths["/badge/{websiteID}.svg"]; !ok {
		t.Error("docs/openapi.yaml must document GET /badge/{websiteID}.svg")
	}

	sort.Strings(registered)
	sort.Strings(specRead)
	if !slices.Equal(registered, specRead) {
		t.Errorf("read-only route mismatch\nregistered (server.go): %v\nspec (docs/openapi.yaml): %v\nmissing from spec: %v\nnot registered: %v",
			registered, specRead, missingStrings(registered, specRead), missingStrings(specRead, registered))
	}

	for i := 1; i < len(registered); i++ {
		if registered[i] == registered[i-1] {
			t.Errorf("duplicate read route %q in server.go", registered[i])
		}
	}
}

// readRoutesFromSource extracts the first field (the chi pattern) of every
// entry in the readRoutes composite literal in server.go. It accepts either a
// short variable declaration or a var declaration so the route list stays easy
// to refactor.
func readRoutesFromSource(t *testing.T, path string) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	var patterns []string
	extract := func(lit *ast.CompositeLit) bool {
		if lit == nil {
			return false
		}
		for _, elt := range lit.Elts {
			inner, ok := elt.(*ast.CompositeLit)
			if !ok || len(inner.Elts) == 0 {
				continue
			}
			basic, ok := inner.Elts[0].(*ast.BasicLit)
			if !ok || basic.Kind != token.STRING {
				continue
			}
			value, err := strconv.Unquote(basic.Value)
			if err != nil {
				t.Fatalf("unquote read route: %v", err)
			}
			patterns = append(patterns, value)
		}
		return len(patterns) > 0
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if len(patterns) > 0 {
			return false
		}
		switch node := n.(type) {
		case *ast.AssignStmt:
			if len(node.Lhs) != 1 || len(node.Rhs) != 1 {
				return true
			}
			ident, ok := node.Lhs[0].(*ast.Ident)
			if !ok || ident.Name != "readRoutes" {
				return true
			}
			lit, ok := node.Rhs[0].(*ast.CompositeLit)
			if !ok {
				return true
			}
			extract(lit)
			return false
		case *ast.ValueSpec:
			for i, name := range node.Names {
				if name.Name != "readRoutes" || i >= len(node.Values) {
					continue
				}
				if lit, ok := node.Values[i].(*ast.CompositeLit); ok {
					extract(lit)
				}
			}
			return false
		}
		return true
	})
	if len(patterns) == 0 {
		t.Fatalf("readRoutes literal not found in %s", path)
	}
	return patterns
}

var (
	openAPIPathLine   = regexp.MustCompile(`^  (/\S*):\s*$`)
	openAPIMethodLine = regexp.MustCompile(`^    (get|put|post|delete|patch|head|options):\s*$`)
)

// openAPIGetPaths extracts path -> method set from the paths section of
// docs/openapi.yaml. The generator validates the full YAML document; this
// focused scan only needs the stable two-space path / four-space method
// layout of the committed spec and involves no third-party YAML dependency in
// the main module.
func openAPIGetPaths(t *testing.T, path string) map[string]map[string]bool {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	paths := map[string]map[string]bool{}
	inPaths := false
	current := ""
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimRight(line, " \t\r")
		if !inPaths {
			if trimmed == "paths:" {
				inPaths = true
			}
			continue
		}
		if line != "" && !strings.HasPrefix(line, " ") {
			break
		}
		if m := openAPIPathLine.FindStringSubmatch(trimmed); m != nil {
			current = m[1]
			if paths[current] == nil {
				paths[current] = map[string]bool{}
			}
			continue
		}
		if m := openAPIMethodLine.FindStringSubmatch(trimmed); m != nil {
			if current == "" {
				t.Fatalf("method %s appears before any path", m[1])
			}
			paths[current][m[1]] = true
		}
	}
	if len(paths) == 0 {
		t.Fatalf("no paths found in %s", path)
	}
	return paths
}

func missingStrings(want, have []string) []string {
	set := make(map[string]bool, len(have))
	for _, v := range have {
		set[v] = true
	}
	var missing []string
	for _, v := range want {
		if !set[v] {
			missing = append(missing, v)
		}
	}
	return missing
}
