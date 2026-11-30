package docs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/infrapi/terraform-provider-generator/runtime"
	"github.com/infrapi/terraform-provider-generator/runtime/docs"
	"github.com/infrapi/terraform-provider-generator/runtime/internal/computetest"
)

// The compute provider's pages: the index, a page per resource and data
// source, their examples when there are.
func TestWrite(t *testing.T) {
	out, examples := t.TempDir(), t.TempDir()
	for rel, content := range map[string]string{
		"provider/provider.tf":                   `provider "compute" {}`,
		"resources/compute_vm/resource.tf":       `resource "compute_vm" "web" {}`,
		"resources/compute_vm/import.sh":         `tofu import compute_vm.web acme/web-1`,
		"data-sources/compute_vm/data-source.tf": `data "compute_vm" "web" {}`,
	} {
		path := filepath.Join(examples, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := runtime.New(runtime.Provider{Name: "compute", Product: "Compute", Env: "COMPUTE", Description: "Manage compute.",
		URLExample: "https://compute.example.com", Roots: computetest.Roots, Resources: computetest.Resources, DataSources: computetest.DataSources})
	if err := docs.Write(p, docs.Options{Out: out, Examples: examples, Product: "Compute", Intro: "The compute API."}); err != nil {
		t.Fatal(err)
	}
	for rel, wants := range map[string][]string{
		"index.md": {"title: Compute provider\n", `page_title: "Provider: Compute"`, "# Compute Provider\n\nManage compute.\n\nThe compute API.",
			"```terraform\nprovider \"compute\" {}\n```", "- `url` (String) Compute's URL"},
		"resources/vm.md": {"title: compute_vm\n", `page_title: "compute_vm Resource - compute"`, "### Required\n\n- `name` (String)",
			"- `labels` (Map of String)", "- `disks` (Attributes List)", "### Nested Schema for `disks`", "## Import", "tofu import compute_vm.web acme/web-1",
			"- `password` (String)"},
		"resources/flavor.md":    {"# compute_flavor (Resource)"},
		"data-sources/vm.md":     {"# compute_vm (Data Source)", `data "compute_vm" "web" {}`, "- `running` (Boolean)", "- `cpus` (Number)", "- `tags` (List of String)"},
		"data-sources/flavor.md": {"# compute_flavor (Data Source)"},
	} {
		data, err := os.ReadFile(filepath.Join(out, rel)) //#nosec G304 -- the test's own directory
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		for _, want := range wants {
			if !strings.Contains(string(data), want) {
				t.Errorf("%s has no %q", rel, want)
			}
		}
	}
	if err := docs.Write(p, docs.Options{Out: filepath.Join(out, "index.md", "x")}); err == nil {
		t.Error("an output under a file: no error")
	}
}
