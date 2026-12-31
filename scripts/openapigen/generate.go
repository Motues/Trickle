package main

import (
	"fmt"
	"go/format"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type generator struct {
	spec *Spec
}

func newGenerator(spec *Spec) *generator { return &generator{spec: spec} }

// Generate returns the generated types.gen.go and client.gen.go sources.
func (g *generator) Generate() ([]byte, []byte, error) {
	if err := g.validateRefs(); err != nil {
		return nil, nil, err
	}
	typesSrc, err := g.generateTypes()
	if err != nil {
		return nil, nil, err
	}
	clientSrc, err := g.generateClient()
	if err != nil {
		return nil, nil, err
	}
	return typesSrc, clientSrc, nil
}

// validateRefs resolves every $ref in parameters, responses and schemas so a
// typo in the contract fails generation even when the reference is not used
// by the generated method signatures (for example an error response).
func (g *generator) validateRefs() error {
	for name, p := range g.spec.Components.Parameters {
		if _, err := g.resolveParam(p); err != nil {
			return fmt.Errorf("components.parameters.%s: %w", name, err)
		}
	}
	for name, r := range g.spec.Components.Responses {
		if _, err := g.resolveResponse(r); err != nil {
			return fmt.Errorf("components.responses.%s: %w", name, err)
		}
		for media, mt := range r.Content {
			if err := g.walkSchemaRefs(mt.Schema, map[string]bool{}); err != nil {
				return fmt.Errorf("components.responses.%s.%s: %w", name, media, err)
			}
		}
	}
	for name, s := range g.spec.Components.Schemas {
		if err := g.walkSchemaRefs(s, map[string]bool{}); err != nil {
			return fmt.Errorf("components.schemas.%s: %w", name, err)
		}
	}
	for path, item := range g.spec.Paths {
		for _, p := range item.Parameters {
			if _, err := g.resolveParam(p); err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
		}
		ops := []*Operation{item.Get, item.Post, item.Put, item.Patch, item.Delete}
		for _, op := range ops {
			if op == nil {
				continue
			}
			for _, p := range op.Parameters {
				if _, err := g.resolveParam(p); err != nil {
					return fmt.Errorf("%s %s: %w", op.OperationID, path, err)
				}
			}
			for code, raw := range op.Responses {
				r, err := g.resolveResponse(raw)
				if err != nil {
					return fmt.Errorf("%s %s response %s: %w", op.OperationID, path, code, err)
				}
				for media, mt := range r.Content {
					if err := g.walkSchemaRefs(mt.Schema, map[string]bool{}); err != nil {
						return fmt.Errorf("%s %s response %s %s: %w", op.OperationID, path, code, media, err)
					}
				}
			}
		}
	}
	return nil
}

func (g *generator) walkSchemaRefs(s *Schema, seen map[string]bool) error {
	if s == nil {
		return nil
	}
	if s.Ref != "" {
		if _, err := g.lookupSchema(s.Ref); err != nil {
			return err
		}
		if seen[s.Ref] {
			return nil
		}
		seen[s.Ref] = true
		target, _ := g.lookupSchema(s.Ref)
		return g.walkSchemaRefs(target, seen)
	}
	if s.Items != nil {
		if err := g.walkSchemaRefs(s.Items, seen); err != nil {
			return err
		}
	}
	for _, child := range s.Properties {
		if err := g.walkSchemaRefs(child, seen); err != nil {
			return err
		}
	}
	if s.AdditionalProperties != nil {
		if err := g.walkSchemaRefs(s.AdditionalProperties, seen); err != nil {
			return err
		}
	}
	for _, list := range [][]*Schema{s.AllOf, s.OneOf, s.AnyOf} {
		for _, child := range list {
			if err := g.walkSchemaRefs(child, seen); err != nil {
				return err
			}
		}
	}
	return nil
}

type opInfo struct {
	Path   string
	Op     Operation
	Params []Parameter
}

func (g *generator) operations() ([]opInfo, error) {
	var ops []opInfo
	seen := map[string]string{}
	for path, item := range g.spec.Paths {
		methods := []struct {
			name string
			op   *Operation
		}{
			{"get", item.Get}, {"post", item.Post}, {"put", item.Put}, {"patch", item.Patch}, {"delete", item.Delete},
		}
		for _, m := range methods {
			if m.op == nil {
				continue
			}
			if m.name != "get" {
				return nil, fmt.Errorf("%s %s: the read-only client only supports GET operations", strings.ToUpper(m.name), path)
			}
			if m.op.OperationID == "" {
				return nil, fmt.Errorf("GET %s: missing operationId", path)
			}
			if !m.op.ReadOnly {
				return nil, fmt.Errorf("GET %s: missing x-trickle-read-only: true", path)
			}
			if prev, ok := seen[m.op.OperationID]; ok {
				return nil, fmt.Errorf("duplicate operationId %q (%s and %s)", m.op.OperationID, prev, path)
			}
			seen[m.op.OperationID] = path
			params, err := g.mergeParams(item.Parameters, m.op.Parameters)
			if err != nil {
				return nil, fmt.Errorf("GET %s: %w", path, err)
			}
			ops = append(ops, opInfo{Path: path, Op: *m.op, Params: params})
		}
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].Op.OperationID < ops[j].Op.OperationID })
	return ops, nil
}

func (g *generator) mergeParams(pathParams, opParams []Parameter) ([]Parameter, error) {
	var out []Parameter
	index := map[string]int{}
	add := func(list []Parameter) error {
		for _, raw := range list {
			p, err := g.resolveParam(raw)
			if err != nil {
				return err
			}
			if p.Name == "" || p.In == "" {
				return fmt.Errorf("parameter is missing name or in")
			}
			key := p.In + ":" + p.Name
			if i, ok := index[key]; ok {
				out[i] = p
				continue
			}
			index[key] = len(out)
			out = append(out, p)
		}
		return nil
	}
	if err := add(pathParams); err != nil {
		return nil, err
	}
	if err := add(opParams); err != nil {
		return nil, err
	}
	return out, nil
}

type fieldDef struct {
	Name     string
	Schema   *Schema
	Required bool
}

func (g *generator) objectFields(s *Schema) ([]fieldDef, error) {
	props := map[string]*Schema{}
	required := map[string]bool{}
	var collect func(sc *Schema, stack map[string]bool) error
	collect = func(sc *Schema, stack map[string]bool) error {
		if sc == nil {
			return nil
		}
		if sc.Ref != "" {
			if stack[sc.Ref] {
				return fmt.Errorf("cyclic allOf reference %s", sc.Ref)
			}
			stack[sc.Ref] = true
			defer delete(stack, sc.Ref)
			target, err := g.lookupSchema(sc.Ref)
			if err != nil {
				return err
			}
			return collect(target, stack)
		}
		for _, b := range sc.AllOf {
			if err := collect(b, stack); err != nil {
				return err
			}
		}
		for k, v := range sc.Properties {
			props[k] = v
		}
		for _, r := range sc.Required {
			required[r] = true
		}
		return nil
	}
	if err := collect(s, map[string]bool{}); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]fieldDef, 0, len(names))
	for _, name := range names {
		out = append(out, fieldDef{Name: name, Schema: props[name], Required: required[name]})
	}
	return out, nil
}

func isNullSchema(s *Schema) bool {
	if s == nil {
		return false
	}
	switch t := s.Type.(type) {
	case string:
		return t == "null"
	case []any:
		if len(t) == 0 {
			return false
		}
		for _, v := range t {
			if sv, _ := v.(string); sv != "null" {
				return false
			}
		}
		return true
	}
	return false
}

func nonNullBranches(s *Schema) []*Schema {
	branches := s.OneOf
	if len(branches) == 0 {
		branches = s.AnyOf
	}
	out := make([]*Schema, 0, len(branches))
	for _, b := range branches {
		if !isNullSchema(b) {
			out = append(out, b)
		}
	}
	return out
}

func hasNullBranch(s *Schema) bool {
	for _, b := range s.OneOf {
		if isNullSchema(b) {
			return true
		}
	}
	for _, b := range s.AnyOf {
		if isNullSchema(b) {
			return true
		}
	}
	return false
}

func (g *generator) isStringLike(s *Schema) bool {
	if s == nil {
		return false
	}
	if s.Ref != "" {
		target, err := g.lookupSchema(s.Ref)
		if err != nil {
			return false
		}
		return g.isStringLike(target)
	}
	if len(s.OneOf) > 0 || len(s.AnyOf) > 0 {
		branches := nonNullBranches(s)
		if len(branches) == 0 {
			return false
		}
		for _, b := range branches {
			if !g.isStringLike(b) {
				return false
			}
		}
		return true
	}
	switch t := s.Type.(type) {
	case string:
		return t == "string"
	case []any:
		for _, v := range t {
			if sv, _ := v.(string); sv == "string" {
				return true
			}
		}
		return false
	}
	return len(s.Enum) > 0
}

func (g *generator) isObjectLike(s *Schema) bool {
	return g.isObjectLikeSeen(s, map[string]bool{})
}

func (g *generator) isObjectLikeSeen(s *Schema, seen map[string]bool) bool {
	if s == nil {
		return false
	}
	if s.Ref != "" {
		if seen[s.Ref] {
			return false
		}
		seen[s.Ref] = true
		target, err := g.lookupSchema(s.Ref)
		if err != nil {
			return false
		}
		return g.isObjectLikeSeen(target, seen)
	}
	if len(s.OneOf) > 0 || len(s.AnyOf) > 0 {
		for _, b := range nonNullBranches(s) {
			if g.isObjectLikeSeen(b, seen) {
				return true
			}
		}
		return false
	}
	if len(s.AllOf) > 0 {
		return true
	}
	if len(s.Properties) > 0 || s.AdditionalProperties != nil {
		return true
	}
	switch t := s.Type.(type) {
	case string:
		return t == "object"
	case []any:
		for _, v := range t {
			if sv, _ := v.(string); sv == "object" {
				return true
			}
		}
	}
	return false
}

func (g *generator) goType(s *Schema, required bool) (string, error) {
	if s == nil {
		return "", fmt.Errorf("missing schema")
	}
	if s.Ref != "" {
		name := refName(s.Ref)
		target, err := g.lookupSchema(s.Ref)
		if err != nil {
			return "", err
		}
		if !required && g.isObjectLike(target) {
			return "*" + name, nil
		}
		return name, nil
	}
	typeStr, nullable := schemaType(s)
	if hasNullBranch(s) {
		nullable = true
	}
	if len(s.OneOf) > 0 || len(s.AnyOf) > 0 {
		branches := nonNullBranches(s)
		if len(branches) == 0 {
			return "", fmt.Errorf("schema has no non-null branches")
		}
		allStrings := true
		for _, b := range branches {
			if !g.isStringLike(b) {
				allStrings = false
			}
		}
		if allStrings && len(branches) > 1 {
			if nullable {
				return "*string", nil
			}
			return "string", nil
		}
		if len(branches) != 1 {
			return "", fmt.Errorf("unsupported union schema")
		}
		inner, err := g.goType(branches[0], true)
		if err != nil {
			return "", err
		}
		if nullable {
			return "*" + strings.TrimPrefix(inner, "*"), nil
		}
		return inner, nil
	}
	var typ string
	switch typeStr {
	case "string":
		typ = "string"
	case "integer":
		typ = "int64"
	case "number":
		typ = "float64"
	case "boolean":
		typ = "bool"
	case "array":
		if s.Items == nil {
			return "", fmt.Errorf("array schema has no items")
		}
		itemType, err := g.goType(s.Items, true)
		if err != nil {
			return "", err
		}
		typ = "[]" + itemType
	case "object":
		if len(s.Properties) > 0 || len(s.AllOf) > 0 {
			return "", fmt.Errorf("inline object schema is not supported; define a component schema")
		}
		if s.AdditionalProperties != nil {
			valType, err := g.goType(s.AdditionalProperties, true)
			if err != nil {
				return "", err
			}
			typ = "map[string]" + valType
		} else {
			typ = "map[string]any"
		}
	case "":
		if len(s.Properties) > 0 || len(s.AllOf) > 0 {
			return "", fmt.Errorf("inline object schema is not supported; define a component schema")
		}
		if s.AdditionalProperties != nil {
			valType, err := g.goType(s.AdditionalProperties, true)
			if err != nil {
				return "", err
			}
			typ = "map[string]" + valType
		} else if len(s.Enum) > 0 {
			typ = "string"
		} else {
			return "", fmt.Errorf("schema has no type")
		}
	default:
		return "", fmt.Errorf("unsupported schema type %q", typeStr)
	}
	if nullable {
		return "*" + typ, nil
	}
	return typ, nil
}

func schemaType(s *Schema) (string, bool) {
	switch t := s.Type.(type) {
	case string:
		return t, false
	case []any:
		var typeStr string
		nullable := false
		for _, v := range t {
			sv, _ := v.(string)
			if sv == "null" {
				nullable = true
				continue
			}
			if sv != "" {
				typeStr = sv
			}
		}
		return typeStr, nullable
	}
	return "", false
}

func (g *generator) enumValues(s *Schema) []string {
	var out []string
	seen := map[string]bool{}
	add := func(v string) {
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	var walk func(sc *Schema, depth int)
	walk = func(sc *Schema, depth int) {
		if sc == nil || depth > 8 {
			return
		}
		for _, v := range sc.Enum {
			if sv, ok := v.(string); ok {
				add(sv)
			}
		}
		for _, b := range sc.OneOf {
			walk(b, depth+1)
		}
		for _, b := range sc.AnyOf {
			walk(b, depth+1)
		}
		if sc.Ref != "" {
			if target, err := g.lookupSchema(sc.Ref); err == nil {
				walk(target, depth+1)
			}
		}
	}
	walk(s, 0)
	return out
}

func (g *generator) generateTypes() ([]byte, error) {
	var b strings.Builder
	b.WriteString("// Code generated by scripts/openapigen from docs/openapi.yaml. DO NOT EDIT.\n\npackage client\n\n")
	names := make([]string, 0, len(g.spec.Components.Schemas))
	for name := range g.spec.Components.Schemas {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		chunk, err := g.generateSchema(name, g.spec.Components.Schemas[name])
		if err != nil {
			return nil, fmt.Errorf("schema %s: %w", name, err)
		}
		b.WriteString(chunk)
		b.WriteString("\n")
	}
	return formatSource([]byte(b.String()))
}

func (g *generator) generateSchema(name string, s *Schema) (string, error) {
	var b strings.Builder
	desc := commentText(s.Description)
	if g.isStringLike(s) {
		b.WriteString("// " + name)
		if desc != "" {
			b.WriteString(" " + desc)
		}
		b.WriteString("\ntype " + name + " string\n")
		vals := g.enumValues(s)
		if len(vals) > 0 {
			b.WriteString("\nconst (\n")
			for _, v := range vals {
				b.WriteString("\t" + enumConstName(name, v) + " " + name + " = " + strconv.Quote(v) + "\n")
			}
			b.WriteString(")\n")
		}
		return b.String(), nil
	}
	if !g.isObjectLike(s) {
		return "", fmt.Errorf("unsupported schema kind")
	}
	fields, err := g.objectFields(s)
	if err != nil {
		return "", err
	}
	if len(fields) == 0 {
		valType := "any"
		if s.AdditionalProperties != nil {
			valType, err = g.goType(s.AdditionalProperties, true)
			if err != nil {
				return "", err
			}
		}
		b.WriteString("// " + name)
		if desc != "" {
			b.WriteString(" " + desc)
		}
		b.WriteString("\ntype " + name + " map[string]" + valType + "\n")
		return b.String(), nil
	}
	b.WriteString("// " + name)
	if desc != "" {
		b.WriteString(" " + desc)
	}
	b.WriteString("\ntype " + name + " struct {\n")
	for _, f := range fields {
		typ, err := g.goType(f.Schema, f.Required)
		if err != nil {
			return "", fmt.Errorf("field %s: %w", f.Name, err)
		}
		fdesc := commentText(f.Schema.Description)
		if fdesc != "" {
			b.WriteString("\t// " + goName(f.Name) + " " + fdesc + "\n")
		}
		tag := f.Name
		if !f.Required {
			tag += ",omitempty"
		}
		b.WriteString("\t" + goName(f.Name) + " " + typ + " `json:\"" + tag + "\"`\n")
	}
	b.WriteString("}\n")
	return b.String(), nil
}

func (g *generator) generateClient() ([]byte, error) {
	ops, err := g.operations()
	if err != nil {
		return nil, err
	}
	var body strings.Builder
	for _, op := range ops {
		chunk, err := g.generateOperation(op)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op.Op.OperationID, err)
		}
		body.WriteString(chunk)
		body.WriteString("\n")
	}
	text := body.String()
	var imports []string
	if strings.Contains(text, "context.Context") {
		imports = append(imports, "\"context\"")
	}
	if strings.Contains(text, "io.ReadCloser") {
		imports = append(imports, "\"io\"")
	}
	if strings.Contains(text, "http.MethodGet") {
		imports = append(imports, "\"net/http\"")
	}
	if strings.Contains(text, "url.") {
		imports = append(imports, "\"net/url\"")
	}
	var b strings.Builder
	b.WriteString("// Code generated by scripts/openapigen from docs/openapi.yaml. DO NOT EDIT.\n\npackage client\n\n")
	if len(imports) > 0 {
		b.WriteString("import (\n")
		for _, imp := range imports {
			b.WriteString("\t" + imp + "\n")
		}
		b.WriteString(")\n\n")
	}
	b.WriteString(text)
	return formatSource([]byte(b.String()))
}

func (g *generator) generateOperation(op opInfo) (string, error) {
	var pathParams, requiredQuery, optionalQuery []Parameter
	for _, p := range op.Params {
		switch p.In {
		case "path":
		case "query":
			if p.Required {
				requiredQuery = append(requiredQuery, p)
			} else {
				optionalQuery = append(optionalQuery, p)
			}
		default:
			return "", fmt.Errorf("unsupported parameter location %q", p.In)
		}
	}
	for _, name := range pathPlaceholders(op.Path) {
		found := false
		for _, p := range op.Params {
			if p.In == "path" && p.Name == name {
				pathParams = append(pathParams, p)
				found = true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("missing path parameter %q", name)
		}
	}
	for _, p := range op.Params {
		if p.In != "path" {
			continue
		}
		declared := false
		for _, name := range pathPlaceholders(op.Path) {
			if name == p.Name {
				declared = true
				break
			}
		}
		if !declared {
			return "", fmt.Errorf("path parameter %q is not present in the path template", p.Name)
		}
	}
	resp, err := g.operationResponse(op)
	if err != nil {
		return "", err
	}
	method := goName(op.Op.OperationID)
	var b strings.Builder
	if len(optionalQuery) > 0 {
		b.WriteString("// " + method + "Params holds the optional query parameters for " + method + ".\n")
		b.WriteString("// A nil value uses the server defaults.\n")
		b.WriteString("type " + method + "Params struct {\n")
		for _, p := range optionalQuery {
			typ, err := g.goType(p.Schema, false)
			if err != nil {
				return "", fmt.Errorf("parameter %s: %w", p.Name, err)
			}
			field := goName(p.Name)
			if desc := commentText(p.Description); desc != "" {
				b.WriteString("\t// " + field + " " + desc + "\n")
			}
			b.WriteString("\t" + field + " " + typ + "\n")
		}
		b.WriteString("}\n\n")
	}
	args := []string{"ctx context.Context"}
	for _, p := range pathParams {
		typ, err := g.goType(p.Schema, true)
		if err != nil {
			return "", err
		}
		args = append(args, argName(p)+" "+typ)
	}
	for _, p := range requiredQuery {
		typ, err := g.goType(p.Schema, true)
		if err != nil {
			return "", err
		}
		args = append(args, argName(p)+" "+typ)
	}
	if len(optionalQuery) > 0 {
		args = append(args, "params *"+method+"Params")
	}
	ret := "(*" + resp.Type + ", error)"
	if resp.Stream {
		ret = "(io.ReadCloser, error)"
	}
	if summary := commentText(op.Op.Summary); summary != "" {
		b.WriteString("// " + method + " " + summary + ".\n")
	} else {
		b.WriteString("// " + method + " calls GET " + op.Path + ".\n")
	}
	for _, line := range commentLines(op.Op.Description) {
		b.WriteString("// " + line + "\n")
	}
	if resp.Stream {
		b.WriteString("//\n// The caller must close the returned body.\n")
	}
	b.WriteString("func (c *Client) " + method + "(" + strings.Join(args, ", ") + ") " + ret + " {\n")
	b.WriteString("\tq := url.Values{}\n")
	for _, p := range requiredQuery {
		typ, err := g.goType(p.Schema, true)
		if err != nil {
			return "", err
		}
		b.WriteString("\t" + querySetStmt(p.Name, argName(p), typ) + "\n")
	}
	if len(optionalQuery) > 0 {
		b.WriteString("\tif params != nil {\n")
		for _, p := range optionalQuery {
			typ, err := g.goType(p.Schema, false)
			if err != nil {
				return "", err
			}
			b.WriteString("\t\t" + queryOptionalStmt(p.Name, "params."+goName(p.Name), typ) + "\n")
		}
		b.WriteString("\t}\n")
	}
	pathExpr := g.pathExpr(op.Path, pathParams)
	if resp.Stream {
		b.WriteString("\treturn c.doStream(ctx, http.MethodGet, " + pathExpr + ", q, " + strconv.Quote(resp.Accept) + ")\n")
	} else {
		b.WriteString("\tvar out " + resp.Type + "\n")
		b.WriteString("\tif err := c.doJSON(ctx, http.MethodGet, " + pathExpr + ", q, " + strconv.Quote(resp.Accept) + ", &out); err != nil {\n")
		b.WriteString("\t\treturn nil, err\n\t}\n")
		b.WriteString("\treturn &out, nil\n")
	}
	b.WriteString("}\n")
	return b.String(), nil
}

type responseInfo struct {
	Stream bool
	Accept string
	Type   string
}

func (g *generator) operationResponse(op opInfo) (responseInfo, error) {
	raw, ok := op.Op.Responses["200"]
	if !ok {
		return responseInfo{}, fmt.Errorf("missing 200 response")
	}
	resp, err := g.resolveResponse(raw)
	if err != nil {
		return responseInfo{}, err
	}
	if len(resp.Content) == 0 {
		return responseInfo{}, fmt.Errorf("200 response has no content")
	}
	media := "application/json"
	if _, ok := resp.Content[media]; !ok {
		keys := make([]string, 0, len(resp.Content))
		for k := range resp.Content {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) != 1 {
			return responseInfo{}, fmt.Errorf("200 response has multiple non-JSON media types %v", keys)
		}
		media = keys[0]
	}
	if media == "application/json" {
		mt := resp.Content[media]
		if mt.Schema == nil || mt.Schema.Ref == "" {
			return responseInfo{}, fmt.Errorf("200 JSON response schema must be a component $ref")
		}
		return responseInfo{Accept: media, Type: refName(mt.Schema.Ref)}, nil
	}
	return responseInfo{Stream: true, Accept: media}, nil
}

var pathParamRe = regexp.MustCompile(`\{([A-Za-z0-9_]+)\}`)

func pathPlaceholders(path string) []string {
	matches := pathParamRe.FindAllStringSubmatch(path, -1)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, m[1])
	}
	return out
}

func (g *generator) pathExpr(path string, pathParams []Parameter) string {
	byName := map[string]Parameter{}
	for _, p := range pathParams {
		byName[p.Name] = p
	}
	var parts []string
	last := 0
	for _, loc := range pathParamRe.FindAllStringSubmatchIndex(path, -1) {
		if loc[0] > last {
			parts = append(parts, strconv.Quote(path[last:loc[0]]))
		}
		name := path[loc[2]:loc[3]]
		parts = append(parts, "url.PathEscape("+argName(byName[name])+")")
		last = loc[1]
	}
	if last < len(path) {
		parts = append(parts, strconv.Quote(path[last:]))
	}
	if len(parts) == 0 {
		return strconv.Quote(path)
	}
	return strings.Join(parts, " + ")
}

func querySetStmt(name, arg, typ string) string {
	switch {
	case typ == "string":
		return "q.Set(" + strconv.Quote(name) + ", " + arg + ")"
	case typ == "int64":
		return "setQueryInt(q, " + strconv.Quote(name) + ", " + arg + ")"
	case strings.HasPrefix(typ, "[]"):
		return "addQuery(q, " + strconv.Quote(name) + ", " + arg + ")"
	default:
		return "q.Set(" + strconv.Quote(name) + ", string(" + arg + "))"
	}
}

func queryOptionalStmt(name, expr, typ string) string {
	switch {
	case typ == "string":
		return "setQuery(q, " + strconv.Quote(name) + ", " + expr + ")"
	case typ == "int64":
		return "setQueryInt(q, " + strconv.Quote(name) + ", " + expr + ")"
	case strings.HasPrefix(typ, "[]"):
		return "addQuery(q, " + strconv.Quote(name) + ", " + expr + ")"
	default:
		return "setQuery(q, " + strconv.Quote(name) + ", string(" + expr + "))"
	}
}

func argName(p Parameter) string {
	if p.GoName != "" {
		return p.GoName
	}
	name := lowerFirst(goName(p.Name))
	if isKeyword(name) {
		name += "Param"
	}
	return name
}

var initialisms = map[string]string{
	"id": "ID", "url": "URL", "utm": "UTM", "ai": "AI", "os": "OS",
	"lcp": "LCP", "inp": "INP", "cls": "CLS", "fcp": "FCP", "ttfb": "TTFB",
	"api": "API", "sse": "SSE", "csv": "CSV", "svg": "SVG", "http": "HTTP",
}

func splitWords(s string) []string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = nil
		}
	}
	runes := []rune(s)
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if unicode.IsUpper(r) && len(cur) > 0 {
			prev := cur[len(cur)-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return words
}

func goName(s string) string {
	words := splitWords(s)
	for i, w := range words {
		lower := strings.ToLower(w)
		if up, ok := initialisms[lower]; ok {
			words[i] = up
			continue
		}
		runes := []rune(w)
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
		}
		words[i] = string(runes)
	}
	return strings.Join(words, "")
}

func lowerFirst(s string) string {
	runes := []rune(s)
	if len(runes) == 0 {
		return s
	}
	runes[0] = unicode.ToLower(runes[0])
	return string(runes)
}

func enumConstName(typeName, value string) string {
	return typeName + goName(value)
}

func commentText(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

func commentLines(s string) []string {
	s = strings.ReplaceAll(s, "\r", "")
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func isKeyword(s string) bool {
	switch s {
	case "break", "default", "func", "interface", "select", "case", "defer", "go", "map", "struct", "chan", "else", "goto", "package", "switch", "const", "fallthrough", "if", "range", "type", "continue", "for", "import", "return", "var":
		return true
	}
	return false
}

func formatSource(src []byte) ([]byte, error) {
	out, err := format.Source(src)
	if err != nil {
		return nil, fmt.Errorf("gofmt generated source: %w\n%s", err, src)
	}
	return out, nil
}
