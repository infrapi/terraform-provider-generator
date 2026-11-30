package main

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// contract is an InfraPI API's OpenAPI 3.0 contract, as much of it as the
// generator reads.
type contract struct {
	file string
	Info struct {
		Group string `yaml:"x-infrapi-group"`
	} `yaml:"info"`
	// Paths keeps the order they are written in: the resources come in it.
	Paths      yaml.Node `yaml:"paths"`
	Components struct {
		Schemas    map[string]*schemaDoc `yaml:"schemas"`
		Parameters map[string]*paramDoc  `yaml:"parameters"`
	} `yaml:"components"`
	paths   []pathItem
	version string
}

// pathItem is one of the contract's paths, relative to its group's root:
// /namespaces/{namespace}/vms.
type pathItem struct {
	Rel        string
	Parameters []*paramDoc `yaml:"parameters"`
	Get        *operation  `yaml:"get"`
	Post       *operation  `yaml:"post"`
	Put        *operation  `yaml:"put"`
	Delete     *operation  `yaml:"delete"`
}

type operation struct {
	OperationID string      `yaml:"operationId"`
	Parameters  []*paramDoc `yaml:"parameters"`
	RequestBody *struct {
		Content map[string]struct {
			Schema *schemaDoc `yaml:"schema"`
		} `yaml:"content"`
	} `yaml:"requestBody"`
	Responses map[string]struct {
		Content map[string]struct {
			Schema *schemaDoc `yaml:"schema"`
		} `yaml:"content"`
	} `yaml:"responses"`
	Terraform yaml.Node `yaml:"x-infrapi-terraform"`
}

type paramDoc struct {
	Ref         string `yaml:"$ref"`
	Name        string `yaml:"name"`
	In          string `yaml:"in"`
	Description string `yaml:"description"`
}

type schemaDoc struct {
	Ref         string     `yaml:"$ref"`
	Type        string     `yaml:"type"`
	Description string     `yaml:"description"`
	Enum        []string   `yaml:"enum"`
	Required    []string   `yaml:"required"`
	ReadOnly    bool       `yaml:"readOnly"`
	WriteOnly   bool       `yaml:"writeOnly"`
	Items       *schemaDoc `yaml:"items"`
	Properties  yaml.Node  `yaml:"properties"`
	// AdditionalProperties is a schema (a map's values), or true or false
	// (a closed object's): additional reads it.
	AdditionalProperties yaml.Node    `yaml:"additionalProperties"`
	OneOf                []*schemaDoc `yaml:"oneOf"`
	Terraform            yaml.Node    `yaml:"x-infrapi-terraform"`
	props                map[string]*schemaDoc
	order                []string
}

// opExtension is an operation's x-infrapi-terraform: false leaves its
// resource or data source out; defaults, on a create, are the properties
// the API sets when the request leaves them out (a nested one
// parent.child).
type opExtension struct {
	Skip     bool
	Defaults []string `yaml:"defaults"`
}

// propExtension is a property's x-infrapi-terraform: stable, a read-only
// property that never changes once set (the plan keeps it); sensitive, one
// a state must not show.
type propExtension struct {
	Stable    bool `yaml:"stable"`
	Sensitive bool `yaml:"sensitive"`
}

func (o *operation) extension() (opExtension, error) {
	var e opExtension
	switch o.Terraform.Kind {
	case 0:
	case yaml.ScalarNode:
		var on bool
		if err := o.Terraform.Decode(&on); err != nil || on {
			return e, fmt.Errorf("%s: x-infrapi-terraform: false, or {defaults: [...]}", o.OperationID)
		}
		e.Skip = true
	default:
		if err := o.Terraform.Decode(&e); err != nil {
			return e, fmt.Errorf("%s: x-infrapi-terraform: %w", o.OperationID, err)
		}
	}
	return e, nil
}

func (s *schemaDoc) extension() (propExtension, error) {
	var e propExtension
	if s.Terraform.Kind == 0 {
		return e, nil
	}
	err := s.Terraform.Decode(&e)
	return e, err
}

func readContract(path string) (*contract, error) {
	data, err := os.ReadFile(path) //#nosec G304 -- the contracts given
	if err != nil {
		return nil, err
	}
	c := &contract{file: path}
	if err := yaml.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.Info.Group == "" {
		return nil, fmt.Errorf("%s: no info.x-infrapi-group", path)
	}
	for i := 0; i+1 < len(c.Paths.Content); i += 2 {
		full := c.Paths.Content[i].Value
		rest, ok := strings.CutPrefix(full, "/apis/"+c.Info.Group+"/")
		if !ok {
			return nil, fmt.Errorf("%s: %s is not under /apis/%s/<version>", path, full, c.Info.Group)
		}
		var item pathItem
		if err := c.Paths.Content[i+1].Decode(&item); err != nil {
			return nil, fmt.Errorf("%s: %s: %w", path, full, err)
		}
		version, rel, _ := strings.Cut(rest, "/")
		if c.version == "" {
			c.version = version
		}
		if version != c.version {
			return nil, fmt.Errorf("%s: %s: version %s, the others' %s", path, full, version, c.version)
		}
		item.Rel = "/" + rel
		c.paths = append(c.paths, item)
	}
	return c, nil
}

// root is the group's root: /apis/compute.infrapi.io/v1.
func (c *contract) root() string { return "/apis/" + c.Info.Group + "/" + c.version }

// api is the group's key in Kayra's discovery: its first label, system for
// system.infrapi.io.
func (c *contract) api() string {
	name, _, _ := strings.Cut(c.Info.Group, ".")
	return name
}

// param is the path parameter name of p, resolved.
func (c *contract) param(p *pathItem, name string) (*paramDoc, error) {
	var all []*paramDoc
	all = append(all, p.Parameters...)
	for _, o := range []*operation{p.Get, p.Put, p.Delete, p.Post} {
		if o != nil {
			all = append(all, o.Parameters...)
		}
	}
	for _, d := range all {
		if d.Ref != "" {
			ref, ok := strings.CutPrefix(d.Ref, "#/components/parameters/")
			if !ok || c.Components.Parameters[ref] == nil {
				return nil, fmt.Errorf("%s: $ref %s: no such parameter", p.Rel, d.Ref)
			}
			d = c.Components.Parameters[ref]
		}
		if d.In == "path" && d.Name == name {
			return d, nil
		}
	}
	return nil, fmt.Errorf("%s: no path parameter %s", p.Rel, name)
}

func (c *contract) resolve(s *schemaDoc) (*schemaDoc, error) {
	if s == nil {
		return nil, fmt.Errorf("no schema")
	}
	if s.Ref == "" {
		return s, nil
	}
	name, ok := strings.CutPrefix(s.Ref, "#/components/schemas/")
	if !ok {
		return nil, fmt.Errorf("$ref %s: #/components/schemas/<name> only", s.Ref)
	}
	r, ok := c.Components.Schemas[name]
	if !ok {
		return nil, fmt.Errorf("$ref %s: no such schema", s.Ref)
	}
	return r, nil
}

// additional is the schema of s's additionalProperties, a map's values: nil
// when it has none, or says true or false.
func (s *schemaDoc) additional() *schemaDoc {
	if s.AdditionalProperties.Kind != yaml.MappingNode {
		return nil
	}
	var a schemaDoc
	if err := s.AdditionalProperties.Decode(&a); err != nil {
		return nil
	}
	return &a
}

// properties decodes s's properties, in the order they are written.
func (s *schemaDoc) properties() error {
	if s.props != nil || s.Properties.Kind == 0 {
		return nil
	}
	s.props = map[string]*schemaDoc{}
	for i := 0; i+1 < len(s.Properties.Content); i += 2 {
		var p schemaDoc
		if err := s.Properties.Content[i+1].Decode(&p); err != nil {
			return err
		}
		name := s.Properties.Content[i].Value
		s.order = append(s.order, name)
		s.props[name] = &p
	}
	return nil
}

// has tells whether s, resolved, has the top-level property name.
func (c *contract) has(s *schemaDoc, name string) bool {
	r, err := c.resolve(s)
	if err != nil || r.properties() != nil {
		return false
	}
	_, ok := r.props[name]
	return ok
}

// requestSchema is the application/json schema of o's request body: nil
// when it has none.
func (o *operation) requestSchema() *schemaDoc {
	if o.RequestBody == nil {
		return nil
	}
	return o.RequestBody.Content["application/json"].Schema
}

// responseSchema is the application/json schema of o's 200 or 201
// response: nil when it has none.
func (o *operation) responseSchema() *schemaDoc {
	for _, code := range []string{"200", "201"} {
		if r, ok := o.Responses[code]; ok {
			return r.Content["application/json"].Schema
		}
	}
	return nil
}
