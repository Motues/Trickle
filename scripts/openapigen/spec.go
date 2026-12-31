// Package main implements the repo-local OpenAPI client generator.
package main

import (
	"fmt"
	"strings"
)

// Spec is the subset of the OpenAPI document the generator consumes.
type Spec struct {
	OpenAPI    string              `yaml:"openapi"`
	Info       Info                `yaml:"info"`
	Paths      map[string]PathItem `yaml:"paths"`
	Components Components          `yaml:"components"`
}

type Info struct {
	Title       string `yaml:"title"`
	Version     string `yaml:"version"`
	Description string `yaml:"description"`
}

type PathItem struct {
	Parameters []Parameter `yaml:"parameters"`
	Get        *Operation  `yaml:"get"`
	Post       *Operation  `yaml:"post"`
	Put        *Operation  `yaml:"put"`
	Patch      *Operation  `yaml:"patch"`
	Delete     *Operation  `yaml:"delete"`
}

type Operation struct {
	OperationID string                `yaml:"operationId"`
	Summary     string                `yaml:"summary"`
	Description string                `yaml:"description"`
	Tags        []string              `yaml:"tags"`
	Parameters  []Parameter           `yaml:"parameters"`
	Responses   map[string]Response   `yaml:"responses"`
	Security    []map[string][]string `yaml:"security"`
	ReadOnly    bool                  `yaml:"x-trickle-read-only"`
}

type Parameter struct {
	Ref         string  `yaml:"$ref"`
	Name        string  `yaml:"name"`
	In          string  `yaml:"in"`
	Required    bool    `yaml:"required"`
	Description string  `yaml:"description"`
	Schema      *Schema `yaml:"schema"`
	GoName      string  `yaml:"x-go-name"`
}

type Response struct {
	Ref         string               `yaml:"$ref"`
	Description string               `yaml:"description"`
	Content     map[string]MediaType `yaml:"content"`
}

type MediaType struct {
	Schema *Schema `yaml:"schema"`
}

type Schema struct {
	Ref                  string             `yaml:"$ref"`
	Type                 any                `yaml:"type"`
	Format               string             `yaml:"format"`
	Description          string             `yaml:"description"`
	Enum                 []any              `yaml:"enum"`
	Items                *Schema            `yaml:"items"`
	Properties           map[string]*Schema `yaml:"properties"`
	Required             []string           `yaml:"required"`
	AdditionalProperties *Schema            `yaml:"additionalProperties"`
	AllOf                []*Schema          `yaml:"allOf"`
	OneOf                []*Schema          `yaml:"oneOf"`
	AnyOf                []*Schema          `yaml:"anyOf"`
	Pattern              string             `yaml:"pattern"`
}

type Components struct {
	Schemas    map[string]*Schema   `yaml:"schemas"`
	Parameters map[string]Parameter `yaml:"parameters"`
	Responses  map[string]Response  `yaml:"responses"`
}

func refName(ref string) string {
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

func (g *generator) lookupSchema(ref string) (*Schema, error) {
	const prefix = "#/components/schemas/"
	if !strings.HasPrefix(ref, prefix) {
		return nil, fmt.Errorf("unsupported schema ref %q", ref)
	}
	name := strings.TrimPrefix(ref, prefix)
	s, ok := g.spec.Components.Schemas[name]
	if !ok {
		return nil, fmt.Errorf("unknown schema %q", name)
	}
	return s, nil
}

func (g *generator) resolveParam(p Parameter) (Parameter, error) {
	if p.Ref == "" {
		return p, nil
	}
	const prefix = "#/components/parameters/"
	if !strings.HasPrefix(p.Ref, prefix) {
		return p, fmt.Errorf("unsupported parameter ref %q", p.Ref)
	}
	name := strings.TrimPrefix(p.Ref, prefix)
	resolved, ok := g.spec.Components.Parameters[name]
	if !ok {
		return p, fmt.Errorf("unknown parameter %q", name)
	}
	return resolved, nil
}

func (g *generator) resolveResponse(r Response) (Response, error) {
	if r.Ref == "" {
		return r, nil
	}
	const prefix = "#/components/responses/"
	if !strings.HasPrefix(r.Ref, prefix) {
		return r, fmt.Errorf("unsupported response ref %q", r.Ref)
	}
	name := strings.TrimPrefix(r.Ref, prefix)
	resolved, ok := g.spec.Components.Responses[name]
	if !ok {
		return r, fmt.Errorf("unknown response %q", name)
	}
	return resolved, nil
}
