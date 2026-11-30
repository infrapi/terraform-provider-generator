package main

import (
	"bytes"
	"fmt"
	"go/format"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// resource is a Terraform resource over one of a contract's collections.
type resource struct {
	Type, API, Collection, Item, Desc string
	Keys                              []string
	Updatable                         bool
	Fields                            []field
}

// dataSource is a Terraform data source: a GET of an item, or of one of
// its subresources (.../status).
type dataSource struct {
	Type, API, Path, Desc string
	Keys                  []string
	Fields                []field
}

var param = regexp.MustCompile(`\{([^}]+)\}`)

// derive reads c's resources and data sources from its paths:
//
//   - a collection with a POST, create<Name>, whose item, collection/{x},
//     has a GET and a DELETE is the resource <name>, a PUT making it
//     updatable in place;
//   - the item's GET is the data source <name>, and the GET of each of
//     its subresources answering an object, item/<sub>, the data source
//     <name>_<sub>.
//
// The item's path parameters are the keys: the last one is the schema's
// property of its name, or its name; one the schema has not is an
// attribute of the path only.
func derive(c *contract) ([]resource, []dataSource, error) {
	var resources []resource
	var sources []dataSource
	for i := range c.paths {
		col := &c.paths[i]
		if col.Post == nil {
			continue
		}
		item := c.itemOf(col.Rel)
		if item == nil || item.Get == nil || item.Delete == nil {
			continue
		}
		ext, err := col.Post.extension()
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", c.file, err)
		}
		if ext.Skip {
			continue
		}
		name, ok := strings.CutPrefix(col.Post.OperationID, "create")
		if !ok || name == "" {
			return nil, nil, fmt.Errorf("%s: POST %s: operationId %q, create<Name> for its resource's name", c.file, col.Rel, col.Post.OperationID)
		}
		typ := snake(name)
		s := col.Post.requestSchema()
		if s == nil {
			return nil, nil, fmt.Errorf("%s: %s: POST %s has no application/json request body", c.file, typ, col.Rel)
		}
		keys, attrs, pathOnly, err := c.keys(item, s)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %s: %w", c.file, typ, err)
		}
		fields, err := c.fields(s, "", ext.Defaults)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %s: %w", c.file, typ, err)
		}
		for _, d := range ext.Defaults {
			if !c.hasPath(s, d) {
				return nil, nil, fmt.Errorf("%s: %s: default %s: no such property", c.file, typ, d)
			}
		}
		r, err := c.resolve(s)
		if err != nil {
			return nil, nil, err
		}
		resources = append(resources, resource{
			Type: typ, API: c.api(), Collection: rename(col.Rel, attrs), Item: rename(item.Rel, attrs),
			Keys: keys, Updatable: item.Put != nil, Desc: description(r), Fields: withPath(fields, pathOnly),
		})

		gets := []struct {
			typ string
			p   *pathItem
		}{{typ, item}}
		for j := range c.paths {
			sub, ok := strings.CutPrefix(c.paths[j].Rel, item.Rel+"/")
			if ok && !strings.ContainsAny(sub, "/{") && c.paths[j].Get != nil {
				gets = append(gets, struct {
					typ string
					p   *pathItem
				}{typ + "_" + snake(sub), &c.paths[j]})
			}
		}
		for _, g := range gets {
			d, err := c.dataSource(g.typ, g.p, s)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: data %s: %w", c.file, g.typ, err)
			}
			if d != nil {
				sources = append(sources, *d)
			}
		}
	}
	return resources, sources, nil
}

// dataSource is the GET of p, its answer's schema (fallback, the
// resource's, when it names none); nil when it is left out or answers
// something else than an object of properties.
func (c *contract) dataSource(typ string, p *pathItem, fallback *schemaDoc) (*dataSource, error) {
	ext, err := p.Get.extension()
	if err != nil || ext.Skip {
		return nil, err
	}
	s := p.Get.responseSchema()
	if s == nil || s.Ref == "" {
		if !strings.HasSuffix(p.Rel, "}") {
			return nil, nil // a subresource answering no schema of its own: not an object of the generator's
		}
		s = fallback
	}
	r, err := c.resolve(s)
	if err != nil {
		return nil, err
	}
	if err := r.properties(); err != nil || len(r.order) == 0 {
		return nil, err
	}
	keys, attrs, pathOnly, err := c.keys(p, s)
	if err != nil {
		return nil, err
	}
	fields, err := c.fields(s, "", nil)
	if err != nil {
		return nil, err
	}
	return &dataSource{Type: typ, API: c.api(), Path: rename(p.Rel, attrs), Keys: keys, Desc: description(r), Fields: withPath(fields, pathOnly)}, nil
}

// itemOf is the item of the collection rel, rel/{x}.
func (c *contract) itemOf(rel string) *pathItem {
	for i := range c.paths {
		rest, ok := strings.CutPrefix(c.paths[i].Rel, rel+"/")
		if ok && param.MatchString(rest) && param.FindString(rest) == rest {
			return &c.paths[i]
		}
	}
	return nil
}

// keys are the attributes of p's path parameters, in their order, for the
// schema s: attrs maps a parameter to its attribute, pathOnly holds the
// attributes s has not, with their descriptions.
func (c *contract) keys(p *pathItem, s *schemaDoc) (keys []string, attrs, pathOnly map[string]string, err error) {
	params := param.FindAllStringSubmatch(p.Rel, -1)
	attrs, pathOnly = map[string]string{}, map[string]string{}
	for i, m := range params {
		name := m[1]
		attr := name
		if i == len(params)-1 && !c.has(s, name) && c.has(s, "name") {
			attr = "name"
		}
		if !c.has(s, attr) {
			d, err := c.param(p, name)
			if err != nil {
				return nil, nil, nil, err
			}
			pathOnly[attr] = strings.Join(strings.Fields(d.Description), " ")
		}
		attrs[name] = attr
		keys = append(keys, attr)
	}
	return keys, attrs, pathOnly, nil
}

// rename writes rel's path parameters as their attributes.
func rename(rel string, attrs map[string]string) string {
	return param.ReplaceAllStringFunc(rel, func(m string) string { return "{" + attrs[m[1:len(m)-1]] + "}" })
}

// hasPath tells whether s has the property path, parent.child.
func (c *contract) hasPath(s *schemaDoc, path string) bool {
	for _, name := range strings.Split(path, ".") {
		if !c.has(s, name) {
			return false
		}
		r, _ := c.resolve(s)
		s = r.props[name]
		if r, err := c.resolve(s); err == nil && r.Type == "array" && r.Items != nil {
			s = r.Items
		}
	}
	return true
}

// snake is ApiRegistration, VM, HTTPRoute or openapi.json as
// api_registration, vm, http_route and openapi_json: an acronym is one
// word.
func snake(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		switch {
		case unicode.IsUpper(r):
			lowerBefore := i > 0 && (unicode.IsLower(rs[i-1]) || unicode.IsDigit(rs[i-1]))
			acronymEnd := i > 0 && unicode.IsUpper(rs[i-1]) && i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if lowerBefore || acronymEnd {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// runtimePkg is the package the generated definitions are of.
const runtimePkg = "github.com/infrapi/terraform-provider-generator/runtime"

// generate is the Go file of package pkg declaring resourceDefs,
// dataSourceDefs and apiRoots from the contracts, in their order.
func generate(pkg string, files []string) ([]byte, error) {
	var resources []resource
	var sources []dataSource
	var names []string
	roots := map[string]string{}
	var keys []string
	for _, f := range files {
		c, err := readContract(f)
		if err != nil {
			return nil, err
		}
		r, d, err := derive(c)
		if err != nil {
			return nil, err
		}
		resources, sources = append(resources, r...), append(sources, d...)
		if old, ok := roots[c.api()]; ok && old != c.root() {
			return nil, fmt.Errorf("%s: %s, and %s: one key, %s", f, c.root(), old, c.api())
		}
		if _, ok := roots[c.api()]; !ok && c.version != "" {
			keys = append(keys, c.api())
			roots[c.api()] = c.root()
		}
		names = append(names, filepath.Base(f))
	}
	for i, r := range resources {
		if slices.ContainsFunc(resources[:i], func(o resource) bool { return o.Type == r.Type }) {
			return nil, fmt.Errorf("two resources %s", r.Type)
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "// Code generated by terraform-provider-generator from %s. DO NOT EDIT.\n\npackage %s\n\nimport %q\n\n", strings.Join(names, ", "), pkg, runtimePkg)
	b.WriteString("// apiRoots are the groups' roots, by key.\nvar apiRoots = map[string]string{\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "\t%q: %q,\n", k, roots[k])
	}
	b.WriteString("}\n\n")
	b.WriteString("var resourceDefs = []runtime.Resource{\n")
	for _, r := range resources {
		fmt.Fprintf(&b, "\t{Type: %q, API: %q, Collection: %q, Item: %q, Keys: %#v, Updatable: %t, Desc: %q, Fields: ",
			r.Type, r.API, r.Collection, r.Item, r.Keys, r.Updatable, r.Desc)
		writeFields(&b, r.Fields)
		b.WriteString("},\n")
	}
	b.WriteString("}\n\nvar dataSourceDefs = []runtime.DataSource{\n")
	for _, d := range sources {
		fmt.Fprintf(&b, "\t{Type: %q, API: %q, Path: %q, Keys: %#v, Desc: %q, Fields: ", d.Type, d.API, d.Path, d.Keys, d.Desc)
		writeFields(&b, d.Fields)
		b.WriteString("},\n")
	}
	b.WriteString("}\n")
	return format.Source(b.Bytes())
}
