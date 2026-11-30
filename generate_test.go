package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write the golden files again: testdata/kayra/zz_generated.go.golden, runtime/internal/computetest/zz_generated.go")

var kayra = []string{"testdata/kayra/system-v1.yaml", "testdata/kayra/catalog-v1.yaml", "testdata/kayra/rbac-v1.yaml", "testdata/kayra/events-v1.yaml"}

// golden compares generate's output for contracts, package pkg, with
// file: go test -update writes it again.
func golden(t *testing.T, file, pkg string, contracts []string) string {
	t.Helper()
	src, err := generate(pkg, contracts)
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(file, src, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	have, err := os.ReadFile(file) //#nosec G304 -- the test's golden file
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(src, have) {
		t.Errorf("%s is not the contracts' output: go test -update, then read its diff", file)
	}
	return string(src)
}

// Kayra's contracts: its resources from the collections' POST, the data
// sources from the GETs, the rest from x-infrapi-terraform.
func TestGenerate_kayra(t *testing.T) {
	src := golden(t, "testdata/kayra/zz_generated.go.golden", "provider", kayra)
	for _, want := range []string{
		// a resource per collection, its item's GET and DELETE; events have no DELETE
		`{Type: "namespace", API: "system", Collection: "/namespaces", Item: "/namespaces/{name}", Keys: []string{"name"}, Updatable: false`,
		`{Type: "api_registration", API: "catalog", Collection: "/apiregistrations", Item: "/apiregistrations/{name}", Keys: []string{"name"}, Updatable: true`,
		`{Type: "group", API: "authorization", Collection: "/namespaces/{namespace}/groups", Item: "/namespaces/{namespace}/groups/{name}", Keys: []string{"namespace", "name"}`,
		`{Type: "token", API: "authorization", Collection: "/tokens", Item: "/tokens/{id}", Keys: []string{"id"}`,
		// the path's parameter the schema has not, its description the parameter's
		`{Attr: "namespace", Kind: runtime.String, Desc: "The namespace it lives in.", Required: true, PathOnly: true}`,
		`{Attr: "namespace", Kind: runtime.String, Desc: "The namespace subscribing.", Required: true, PathOnly: true}`,
		// a meta-argument's name
		`{Attr: "dependencies", Kind: runtime.Objects`, `JSON: "depends_on"`,
		// x-infrapi-terraform: stable, sensitive, defaults
		`{Attr: "token", Kind: runtime.String, Desc: "Its secret, at its creation only.", ReadOnly: true, Stable: true, Sensitive: true}`,
		`{Attr: "sync_id", Kind: runtime.String`, `Default: true}`,
		`{Attr: "expires_in", Kind: runtime.String`, `WriteOnly: true`,
		`{Attr: "claims", Kind: runtime.StringMap`,
		// a subresource's GET
		`{Type: "api_registration_status", API: "catalog", Path: "/apiregistrations/{name}/status", Keys: []string{"name"}`,
		// the groups' roots
		`"/apis/system.infrapi.io/v1",`, `"/apis/events.infrapi.io/v1",`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("no %s", want)
		}
	}
	for _, not := range []string{`Type: "event"`, `Type: "check"`, `Type: "api_registration_openapi_json"`, `Type: "service_account_token"`} {
		if strings.Contains(src, not) {
			t.Errorf("%s: not a resource or data source of the provider's", not)
		}
	}
}

// A project of infrapi-cli app init: a namespaced resource, a cluster one.
// Its output is runtime/internal/computetest's, which the runtime's tests
// run: it compiles against the runtime.
func TestGenerate_compute(t *testing.T) {
	src := golden(t, "runtime/internal/computetest/zz_generated.go", "computetest", []string{"testdata/compute/compute-v1.yaml"})
	for _, want := range []string{
		`{Type: "vm", API: "compute", Collection: "/namespaces/{namespace}/vms", Item: "/namespaces/{namespace}/vms/{name}", Keys: []string{"namespace", "name"}, Updatable: true`,
		`{Type: "flavor", API: "compute", Collection: "/flavors", Item: "/flavors/{name}", Keys: []string{"name"}, Updatable: true`,
		`{Attr: "size", Kind: runtime.String, Desc: "Its size. One of: small, medium, large."}`,
		`{Attr: "cpus", Kind: runtime.Int`, `{Attr: "labels", Kind: runtime.StringMap`,
		`"compute": "/apis/compute.infrapi.io/v1",`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("no %s", want)
		}
	}
}

// edited is the compute contract with old replaced by new, in a temporary
// directory.
func edited(t *testing.T, old, new string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/compute/compute-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(old)) {
		t.Fatalf("no %q in the compute contract", old)
	}
	file := filepath.Join(t.TempDir(), "compute-v1.yaml")
	if err := os.WriteFile(file, bytes.Replace(data, []byte(old), []byte(new), 1), 0o600); err != nil { //#nosec G703 -- the test's temporary directory
		t.Fatal(err)
	}
	return file
}

// What the generator cannot type or name is refused.
func TestGenerate_refuses(t *testing.T) {
	for name, edit := range map[string][2]string{
		"an object of anything":    {"cpus: {type: integer, description: Its CPUs.}", "cpus: {type: object, description: Anything.}"},
		"a number":                 {"cpus: {type: integer, description: Its CPUs.}", "cpus: {type: number, description: Its CPUs.}"},
		"a map of objects":         {"additionalProperties: {type: string}", "additionalProperties: {type: object}"},
		"stable, not readOnly":     {"cpus: {type: integer, description: Its CPUs.}", "cpus: {type: integer, description: Its CPUs., x-infrapi-terraform: {stable: true}}"},
		"no create<Name>":          {"operationId: createVM", "operationId: addVM"},
		"a default it has not":     {"operationId: createVM", "operationId: createVM\n      x-infrapi-terraform: {defaults: [colour]}"},
		"x-infrapi-terraform: yes": {"operationId: createVM", "operationId: createVM\n      x-infrapi-terraform: true"},
		"a $ref of nothing":        {"required: true\n        content:\n          application/json:\n            schema: {$ref: '#/components/schemas/VM'}", "required: true\n        content:\n          application/json:\n            schema: {$ref: '#/components/schemas/Machine'}"},
		"no group":                 {"x-infrapi-group: compute.infrapi.io", "x-infrapi-group: ''"},
		"a path of another group":  {"/apis/compute.infrapi.io/v1/flavors:", "/apis/storage.infrapi.io/v1/flavors:"},
		"two versions":             {"/apis/compute.infrapi.io/v1/flavors:", "/apis/compute.infrapi.io/v2/flavors:"},
	} {
		if _, err := generate("provider", []string{edited(t, edit[0], edit[1])}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := generate("provider", []string{"testdata/none.yaml"}); err == nil {
		t.Error("no file: no error")
	}
	two := edited(t, "x-infrapi-group: compute.infrapi.io", "x-infrapi-group: compute.infrapi.io")
	if _, err := generate("provider", []string{two, two}); err == nil || !strings.Contains(err.Error(), "two resources vm") {
		t.Errorf("a resource twice: %v", err)
	}
}

// x-infrapi-terraform: false leaves a resource, or a data source, out.
func TestGenerate_skip(t *testing.T) {
	src, err := generate("provider", []string{edited(t, "operationId: createFlavor", "operationId: createFlavor\n      x-infrapi-terraform: false")})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), `Type: "flavor"`) {
		t.Error("flavor generated")
	}
	src, err = generate("provider", []string{edited(t, "operationId: getVM", "operationId: getVM\n      x-infrapi-terraform: false")})
	if err != nil {
		t.Fatal(err)
	}
	if _, data, _ := strings.Cut(string(src), "dataSourceDefs"); strings.Contains(data, `Type: "vm"`) || !strings.Contains(string(src), `Collection: "/namespaces/{namespace}/vms"`) {
		t.Error("the vm resource without its data source: not so")
	}
}

func TestSnake(t *testing.T) {
	for in, want := range map[string]string{
		"ApiRegistration": "api_registration", "VM": "vm", "HTTPRoute": "http_route", "ClusterRoleBinding": "cluster_role_binding",
		"openapi.json": "openapi_json", "status": "status", "S3Bucket": "s3_bucket",
	} {
		if got := snake(in); got != want {
			t.Errorf("snake(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRun(t *testing.T) {
	if err := run("provider", "x.go", nil); err == nil {
		t.Error("no contract: no error")
	}
	out := filepath.Join(t.TempDir(), "zz_generated.go")
	if err := run("mypkg", out, []string{"testdata/compute/compute-v1.yaml"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out) //#nosec G304 -- the test's temporary file
	if err != nil || !bytes.Contains(data, []byte("package mypkg")) {
		t.Errorf("%s: %v", data, err)
	}
	if err := run("provider", out, []string{"testdata/none.yaml"}); err == nil {
		t.Error("no file: no error")
	}
}
