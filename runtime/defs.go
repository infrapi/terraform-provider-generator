// Package runtime is the provider terraform-provider-generator's output
// runs on: a Terraform resource or data source per definition the
// generator wrote from an InfraPI contract (Resource, DataSource), their
// schemas, requests and states built from the definitions' fields only,
// and the client calling the API (lib's pkg/client), behind a Provider
// whose configuration is every InfraPI provider's: url, token, token_file,
// ca_cert, ca_cert_file.
package runtime

// Kind is how a field is typed, as its contract types it.
type Kind int

// The kinds.
const (
	String    Kind = iota // a string, a date-time too
	Bool                  // a boolean
	Int                   // an integer
	Strings               // an array of strings
	StringMap             // an object of strings
	Object                // an object: its Fields
	Objects               // an array of objects: its Fields
)

// Field is one property of a contract's schema, an attribute of the
// resource or data source, under the property's name.
type Field struct {
	Attr string
	// JSON is its property's name, when it is not Attr: a Terraform
	// meta-argument's, depends_on.
	JSON string
	Desc string
	Kind Kind
	// Required: the contract requires it, and it is not read-only.
	Required bool
	// ReadOnly: the API sets it, a request never sends it: computed.
	ReadOnly bool
	// WriteOnly: a request sends it, the API never returns it: the state
	// keeps the configuration's.
	WriteOnly bool
	// Default: the API sets it when the request leaves it out: optional
	// and computed.
	Default bool
	// PathOnly: a parameter of the path, not of the schema: the namespace.
	PathOnly bool
	// Stable: read-only, and never changes once set: the plan keeps it.
	Stable bool
	// Sensitive: the state must not show it.
	Sensitive bool
	Fields    []Field
}

// Resource is a Terraform resource, <provider>_<Type>, over one of a
// contract's schemas: created by a POST on Collection, read, replaced and
// deleted on Item, both relative to API's root (Client.Roots), {attr} an
// attribute's value.
type Resource struct {
	Type, API, Collection, Item string
	// Keys are the attributes naming it, its import id's parts joined by /.
	Keys []string
	// Updatable: the contract replaces it (PUT); otherwise every change
	// replaces it.
	Updatable bool
	Desc      string
	Fields    []Field
}

// DataSource is a Terraform data source, <provider>_<Type>: a GET of Path.
type DataSource struct {
	Type, API, Path string
	Keys            []string
	Desc            string
	Fields          []Field
}

// idField is the id every resource has but one with an id of its own (a
// token's): its keys joined by /, its import id.
var idField = Field{Attr: "id", Kind: String, Desc: "Its id, its import id: its keys joined by /.", ReadOnly: true, Stable: true}

// AllFields are d's fields, its id first.
func (d Resource) AllFields() []Field {
	if hasField(d.Fields, "id") {
		return d.Fields
	}
	return append([]Field{idField}, d.Fields...)
}

// name is f's property's name.
func (f Field) name() string {
	if f.JSON != "" {
		return f.JSON
	}
	return f.Attr
}

// hasField tells whether fields have one of attr.
func hasField(fields []Field, attr string) bool {
	for _, f := range fields {
		if f.Attr == attr {
			return true
		}
	}
	return false
}
