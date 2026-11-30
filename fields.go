package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
)

// reserved are Terraform's meta-arguments: a property of that name is an
// attribute of another.
var reserved = map[string]string{"depends_on": "dependencies", "count": "item_count", "for_each": "for_each_item",
	"provider": "provider_name", "lifecycle": "lifecycle_name", "connection": "connection_name", "provisioner": "provisioner_name"}

// field is an attribute, typed as the contract types its property.
type field struct {
	Attr, JSON, Desc, Kind                                              string
	Required, ReadOnly, WriteOnly, Default, PathOnly, Stable, Sensitive bool
	Fields                                                              []field
}

func (c *contract) fields(s *schemaDoc, prefix string, defaults []string) ([]field, error) {
	s, err := c.resolve(s)
	if err != nil {
		return nil, err
	}
	if err := s.properties(); err != nil {
		return nil, err
	}
	if len(s.order) == 0 {
		return nil, fmt.Errorf("%s: an object without properties: no generic block", strings.TrimSuffix(prefix, "."))
	}
	var out []field
	for _, name := range s.order {
		p := s.props[name]
		attr := name
		if r, ok := reserved[name]; ok && prefix == "" {
			attr = r
		}
		ext, err := p.extension()
		if err != nil {
			return nil, fmt.Errorf("%s%s: x-infrapi-terraform: %w", prefix, name, err)
		}
		if ext.Stable && !p.ReadOnly {
			return nil, fmt.Errorf("%s%s: stable, but not readOnly", prefix, name)
		}
		f := field{
			Attr: attr, JSON: name, Desc: description(p), Required: slices.Contains(s.Required, name) && !p.ReadOnly,
			ReadOnly: p.ReadOnly, WriteOnly: p.WriteOnly, Default: slices.Contains(defaults, prefix+name),
			Stable: ext.Stable, Sensitive: ext.Sensitive,
		}
		r, err := c.resolve(p)
		if err != nil {
			return nil, err
		}
		if f.Desc == "" {
			f.Desc = description(r)
		}
		switch {
		case r.Type == "string":
			f.Kind = "String"
		case r.Type == "boolean":
			f.Kind = "Bool"
		case r.Type == "integer":
			f.Kind = "Int"
		case r.Type == "array":
			item, err := c.resolve(r.Items)
			if err != nil {
				return nil, err
			}
			if item.Type == "string" {
				f.Kind = "Strings"
				break
			}
			f.Kind = "Objects"
			if f.Fields, err = c.fields(r.Items, prefix+name+".", defaults); err != nil {
				return nil, err
			}
		case r.Type == "object" && r.additional() != nil:
			if r.additional().Type != "string" {
				return nil, fmt.Errorf("%s%s: a map of strings only", prefix, name)
			}
			f.Kind = "StringMap"
		case r.Type == "object":
			f.Kind = "Object"
			if f.Fields, err = c.fields(p, prefix+name+".", defaults); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("%s%s: type %q", prefix, name, r.Type)
		}
		out = append(out, f)
	}
	return out, nil
}

func description(s *schemaDoc) string {
	d := strings.Join(strings.Fields(s.Description), " ")
	if len(s.Enum) > 0 {
		d += " One of: " + strings.Join(s.Enum, ", ") + "."
	}
	return strings.TrimSpace(d)
}

// withPath puts the attributes of the path only first, sorted.
func withPath(fields []field, pathOnly map[string]string) []field {
	var extra []field
	for _, attr := range slices.Sorted(func(yield func(string) bool) {
		for k := range pathOnly {
			if !yield(k) {
				return
			}
		}
	}) {
		extra = append(extra, field{Attr: attr, Desc: pathOnly[attr], Kind: "String", Required: true, PathOnly: true})
	}
	return append(extra, fields...)
}

func writeFields(b *bytes.Buffer, fields []field) {
	b.WriteString("[]runtime.Field{\n")
	for _, f := range fields {
		fmt.Fprintf(b, "{Attr: %q, Kind: runtime.%s, Desc: %q", f.Attr, f.Kind, f.Desc)
		if f.JSON != f.Attr && f.JSON != "" {
			fmt.Fprintf(b, ", JSON: %q", f.JSON)
		}
		for _, flag := range []struct {
			name string
			on   bool
		}{{"Required", f.Required}, {"ReadOnly", f.ReadOnly}, {"WriteOnly", f.WriteOnly}, {"Default", f.Default},
			{"PathOnly", f.PathOnly}, {"Stable", f.Stable}, {"Sensitive", f.Sensitive}} {
			if flag.on {
				fmt.Fprintf(b, ", %s: true", flag.name)
			}
		}
		if len(f.Fields) > 0 {
			b.WriteString(", Fields: ")
			writeFields(b, f.Fields)
		}
		b.WriteString("},\n")
	}
	b.WriteString("}")
}
