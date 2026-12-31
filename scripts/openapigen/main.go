// Command openapigen generates the typed Go client in client/ from docs/openapi.yaml.
//
// Usage:
//
//	go run . -spec ../../docs/openapi.yaml -out ../../client
//	go run . -spec ../../docs/openapi.yaml -out ../../client -check
//
// The generator only understands the OpenAPI subset used by Trickle's read-only
// contract: GET operations, path/query parameters, component schema refs,
// enums, allOf, nullable oneOf, arrays, maps and string unions. Non-GET
// operations, missing x-trickle-read-only markers and inline response schemas
// are rejected so the contract cannot silently drift from the read-only scope.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

func main() {
	specPath := flag.String("spec", "../../docs/openapi.yaml", "path to the OpenAPI document")
	outDir := flag.String("out", "../../client", "output directory for generated files")
	check := flag.Bool("check", false, "verify generated files are up to date instead of writing")
	flag.Parse()

	raw, err := os.ReadFile(*specPath)
	if err != nil {
		fatal(err)
	}
	var spec Spec
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		fatal(fmt.Errorf("parse %s: %w", *specPath, err))
	}
	if spec.OpenAPI != "3.1.0" {
		fatal(fmt.Errorf("unsupported openapi version %q (want 3.1.0)", spec.OpenAPI))
	}
	typesSrc, clientSrc, err := newGenerator(&spec).Generate()
	if err != nil {
		fatal(err)
	}
	files := map[string][]byte{
		"types.gen.go":  typesSrc,
		"client.gen.go": clientSrc,
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	if *check {
		failed := false
		for _, name := range names {
			path := filepath.Join(*outDir, name)
			got, err := os.ReadFile(path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
				failed = true
				continue
			}
			if !bytes.Equal(got, files[name]) {
				fmt.Fprintf(os.Stderr, "%s is out of date; run make openapi-client\n", path)
				failed = true
			}
		}
		if failed {
			os.Exit(1)
		}
		fmt.Println("openapi client is up to date")
		return
	}

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fatal(err)
	}
	for _, name := range names {
		path := filepath.Join(*outDir, name)
		if err := os.WriteFile(path, files[name], 0o644); err != nil {
			fatal(err)
		}
		fmt.Printf("wrote %s\n", path)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "openapigen:", err)
	os.Exit(1)
}
