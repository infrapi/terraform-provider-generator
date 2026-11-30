package runtime_test

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/infrapi/terraform-provider-generator/runtime"
	"github.com/infrapi/terraform-provider-generator/runtime/internal/computetest"
)

// fakeCompute is the compute API in memory: a POST stores the body at the
// collection's path plus its name, with its metadata; a request sending
// it fails the test.
type fakeCompute struct {
	t       *testing.T
	mu      sync.Mutex
	objects map[string]map[string]any
	agents  []string
	writes  int
}

func newFakeCompute(t *testing.T) (*fakeCompute, *httptest.Server) {
	f := &fakeCompute{t: t, objects: map[string]map[string]any{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeCompute) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.agents = append(f.agents, r.UserAgent())
	if r.Header.Get("Authorization") != "Bearer secret" {
		problem(w, http.StatusUnauthorized, "Unauthorized", "no token")
		return
	}
	key := r.URL.EscapedPath()
	switch r.Method {
	case http.MethodPost, http.MethodPut:
		var in map[string]any
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			problem(w, http.StatusBadRequest, "Bad Request", err.Error())
			return
		}
		if _, ok := in["metadata"]; ok {
			f.t.Errorf("%s %s sends read-only metadata", r.Method, key)
		}
		if r.Method == http.MethodPost {
			name, _ := in["name"].(string)
			key += "/" + name
		} else if _, ok := f.objects[key]; !ok {
			problem(w, http.StatusNotFound, "Not Found", "no "+key)
			return
		}
		created := "2026-11-26T10:00:00Z"
		if old, ok := f.objects[key]; ok {
			created = old["metadata"].(map[string]any)["created_at"].(string)
		}
		f.writes++
		in["metadata"] = map[string]any{"created_at": created, "updated_at": fmt.Sprintf("2026-11-26T10:00:%02dZ", f.writes)}
		f.objects[key] = in
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(in)
	case http.MethodGet:
		o, ok := f.objects[key]
		if !ok {
			problem(w, http.StatusNotFound, "Not Found", "no "+key)
			return
		}
		_ = json.NewEncoder(w).Encode(o)
	case http.MethodDelete:
		if _, ok := f.objects[key]; !ok {
			problem(w, http.StatusNotFound, "Not Found", "no "+key)
			return
		}
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	}
}

func problem(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "title": title, "detail": detail, "solution": "do it right"})
}

func client(t *testing.T, url, token string) *runtime.Client {
	t.Helper()
	c, err := runtime.NewClient(runtime.Connection{URL: url, Token: token, Product: "Compute", Roots: computetest.Roots})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func def(t *testing.T, typ string) runtime.Resource {
	t.Helper()
	for _, d := range computetest.Resources {
		if d.Type == typ {
			return d
		}
	}
	t.Fatalf("no %s", typ)
	return runtime.Resource{}
}

// value is vals as an object of typ: an attribute vals has not is null.
func value(t *testing.T, typ tftypes.Type, vals map[string]any) tftypes.Value {
	t.Helper()
	obj, ok := typ.(tftypes.Object)
	if !ok {
		t.Fatalf("%v: not an object", typ)
	}
	attrs := map[string]tftypes.Value{}
	for name, at := range obj.AttributeTypes {
		v, set := vals[name]
		switch x := v.(type) {
		case nil:
			attrs[name] = tftypes.NewValue(at, nil)
			if set && v == nil {
				attrs[name] = tftypes.NewValue(at, tftypes.UnknownValue)
			}
		case string:
			attrs[name] = tftypes.NewValue(at, x)
		case int:
			attrs[name] = tftypes.NewValue(at, big.NewFloat(float64(x)))
		case map[string]string:
			m := map[string]tftypes.Value{}
			for k, s := range x {
				m[k] = tftypes.NewValue(tftypes.String, s)
			}
			attrs[name] = tftypes.NewValue(at, m)
		case bool:
			attrs[name] = tftypes.NewValue(at, x)
		case []string:
			l := []tftypes.Value{}
			for _, s := range x {
				l = append(l, tftypes.NewValue(tftypes.String, s))
			}
			attrs[name] = tftypes.NewValue(at, l)
		case map[string]any:
			attrs[name] = value(t, at, x)
		case []map[string]any:
			l := []tftypes.Value{}
			for _, o := range x {
				l = append(l, value(t, at.(tftypes.List).ElementType, o))
			}
			attrs[name] = tftypes.NewValue(at, l)
		default:
			t.Fatalf("%s: %T", name, v)
		}
	}
	return tftypes.NewValue(obj, attrs)
}

// attr is v's attribute name, as a Go value: a string, a float64, a
// map[string]string; nil when null.
func attr(t *testing.T, v tftypes.Value, name string) any {
	t.Helper()
	var attrs map[string]tftypes.Value
	if err := v.As(&attrs); err != nil {
		t.Fatal(err)
	}
	a := attrs[name]
	if a.IsNull() {
		return nil
	}
	switch {
	case a.Type().Is(tftypes.String):
		var s string
		_ = a.As(&s)
		return s
	case a.Type().Is(tftypes.Number):
		var n big.Float
		_ = a.As(&n)
		f, _ := n.Float64()
		return f
	case a.Type().Is(tftypes.Bool):
		var b bool
		_ = a.As(&b)
		return b
	}
	var m map[string]tftypes.Value
	if err := a.As(&m); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for k, e := range m {
		var s string
		_ = e.As(&s)
		out[k] = s
	}
	return out
}

func resourceSchema(t *testing.T, r resource.Resource) (tfsdk.State, tftypes.Type) {
	t.Helper()
	ctx := context.Background()
	resp := &resource.SchemaResponse{}
	r.Schema(ctx, resource.SchemaRequest{}, resp)
	typ := resp.Schema.Type().TerraformType(ctx)
	return tfsdk.State{Schema: resp.Schema, Raw: tftypes.NewValue(typ, nil)}, typ
}

func noErrors(t *testing.T, step string, d diag.Diagnostics) {
	t.Helper()
	if d.HasError() {
		t.Fatalf("%s: %v", step, d)
	}
}

// A vm's life: created, read, updated in place, imported, deleted, and
// read once gone.
func TestResourceLifecycle(t *testing.T) {
	ctx := context.Background()
	f, srv := newFakeCompute(t)
	r := runtime.NewResource("compute", def(t, "vm"), client(t, srv.URL, "secret"))
	st, typ := resourceSchema(t, r)

	meta := &resource.MetadataResponse{}
	r.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "compute"}, meta)
	if meta.TypeName != "compute_vm" {
		t.Errorf("type name %q", meta.TypeName)
	}

	plan := value(t, typ, map[string]any{"namespace": "acme", "name": "web-1", "size": "small", "cpus": 2,
		"labels": map[string]string{"team": "web"}, "tags": []string{"a", "b"}, "network": map[string]any{"subnet": "10.0.0.0/24"},
		"disks": []map[string]any{{"name": "root", "gb": 20}}, "password": "s3cret", "id": nil, "metadata": nil, "running": nil})
	cresp := &resource.CreateResponse{State: st}
	r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan{Schema: st.Schema, Raw: plan}}, cresp)
	noErrors(t, "create", cresp.Diagnostics)
	stored := f.objects["/apis/compute.infrapi.io/v1/namespaces/acme/vms/web-1"]
	if stored == nil || stored["size"] != "small" || stored["cpus"] != float64(2) {
		t.Fatalf("stored: %v", f.objects)
	}
	if _, ok := stored["namespace"]; ok {
		t.Error("the path's namespace sent in the body")
	}
	if net, _ := stored["network"].(map[string]any); net["subnet"] != "10.0.0.0/24" || len(stored["tags"].([]any)) != 2 ||
		stored["disks"].([]any)[0].(map[string]any)["gb"] != float64(20) || stored["password"] != "s3cret" {
		t.Errorf("stored: %v", stored)
	}
	// the API never answers a write-only property: the state keeps the plan's
	delete(stored, "password")
	stored["running"] = true
	for name, want := range map[string]any{"id": "acme/web-1", "cpus": float64(2),
		"metadata": map[string]string{"created_at": "2026-11-26T10:00:00Z", "updated_at": "2026-11-26T10:00:01Z"},
		"labels":   map[string]string{"team": "web"}} {
		if got := attr(t, cresp.State.Raw, name); !equal(got, want) {
			t.Errorf("created %s: %v, want %v", name, got, want)
		}
	}

	rresp := &resource.ReadResponse{State: cresp.State}
	r.Read(ctx, resource.ReadRequest{State: cresp.State}, rresp)
	noErrors(t, "read", rresp.Diagnostics)
	if got := attr(t, rresp.State.Raw, "size"); got != "small" {
		t.Errorf("read size %v", got)
	}
	if got := attr(t, rresp.State.Raw, "password"); got != "s3cret" {
		t.Errorf("read password %v: the plan's kept", got)
	}
	if got := attr(t, rresp.State.Raw, "running"); got != true {
		t.Errorf("read running %v", got)
	}

	plan = value(t, typ, map[string]any{"namespace": "acme", "name": "web-1", "size": "large", "cpus": 4,
		"id": "acme/web-1", "metadata": nil, "running": true})
	uresp := &resource.UpdateResponse{State: cresp.State}
	r.Update(ctx, resource.UpdateRequest{Plan: tfsdk.Plan{Schema: st.Schema, Raw: plan}, State: cresp.State}, uresp)
	noErrors(t, "update", uresp.Diagnostics)
	if got := attr(t, uresp.State.Raw, "size"); got != "large" {
		t.Errorf("updated size %v", got)
	}
	if got := attr(t, uresp.State.Raw, "labels"); got != nil {
		t.Errorf("labels left out: %v, want null", got)
	}
	// its metadata the API's: created_at kept, updated_at the update's
	if got, want := attr(t, uresp.State.Raw, "metadata"), map[string]string{"created_at": "2026-11-26T10:00:00Z", "updated_at": "2026-11-26T10:00:02Z"}; !equal(got, want) {
		t.Errorf("updated metadata %v, want %v", got, want)
	}

	iresp := &resource.ImportStateResponse{State: st}
	r.(resource.ResourceWithImportState).ImportState(ctx, resource.ImportStateRequest{ID: "acme/web-1"}, iresp)
	noErrors(t, "import", iresp.Diagnostics)
	if attr(t, iresp.State.Raw, "namespace") != "acme" || attr(t, iresp.State.Raw, "name") != "web-1" {
		t.Errorf("imported: %v", iresp.State.Raw)
	}
	bad := &resource.ImportStateResponse{State: st}
	r.(resource.ResourceWithImportState).ImportState(ctx, resource.ImportStateRequest{ID: "web-1"}, bad)
	if !bad.Diagnostics.HasError() || !strings.Contains(bad.Diagnostics.Errors()[0].Detail(), "namespace/name") {
		t.Errorf("an id of one part: %v", bad.Diagnostics)
	}

	dresp := &resource.DeleteResponse{State: uresp.State}
	r.Delete(ctx, resource.DeleteRequest{State: uresp.State}, dresp)
	noErrors(t, "delete", dresp.Diagnostics)
	if len(f.objects) != 0 {
		t.Errorf("left: %v", f.objects)
	}
	r.Delete(ctx, resource.DeleteRequest{State: uresp.State}, dresp)
	noErrors(t, "deleting what is gone", dresp.Diagnostics)

	gone := &resource.ReadResponse{State: uresp.State}
	r.Read(ctx, resource.ReadRequest{State: uresp.State}, gone)
	noErrors(t, "read gone", gone.Diagnostics)
	if !gone.State.Raw.IsNull() {
		t.Error("a vm gone stays in the state")
	}
	put := &resource.UpdateResponse{State: uresp.State}
	r.Update(ctx, resource.UpdateRequest{Plan: tfsdk.Plan{Schema: st.Schema, Raw: plan}, State: uresp.State}, put)
	if !put.Diagnostics.HasError() || !strings.Contains(put.Diagnostics.Errors()[0].Summary(), "Updating compute_vm: Compute answered 404 Not Found") {
		t.Errorf("updating what is gone: %v", put.Diagnostics)
	}
}

func equal(a, b any) bool {
	am, aok := a.(map[string]string)
	bm, bok := b.(map[string]string)
	if aok && bok {
		if len(am) != len(bm) {
			return false
		}
		for k, v := range am {
			if bm[k] != v {
				return false
			}
		}
		return true
	}
	return a == b
}

// A resource without a PUT is replaced by every change: an update is the
// plan's mistake.
func TestResource_notUpdatable(t *testing.T) {
	ctx := context.Background()
	_, srv := newFakeCompute(t)
	d := def(t, "flavor")
	d.Updatable = false
	r := runtime.NewResource("compute", d, client(t, srv.URL, "secret"))
	st, typ := resourceSchema(t, r)
	plan := value(t, typ, map[string]any{"name": "small"})
	resp := &resource.UpdateResponse{State: st}
	r.Update(ctx, resource.UpdateRequest{Plan: tfsdk.Plan{Schema: st.Schema, Raw: plan}, State: st}, resp)
	if !resp.Diagnostics.HasError() {
		t.Error("no error")
	}
	cresp := &resource.CreateResponse{State: st}
	r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan{Schema: st.Schema, Raw: value(t, typ, map[string]any{})}}, cresp)
	if !cresp.Diagnostics.HasError() {
		t.Error("a create without its name: no error")
	}
}

// The API's problem, its solution, is the diagnostic.
func TestResource_problem(t *testing.T) {
	ctx := context.Background()
	_, srv := newFakeCompute(t)
	r := runtime.NewResource("compute", def(t, "flavor"), client(t, srv.URL, "wrong"))
	st, typ := resourceSchema(t, r)
	resp := &resource.ReadResponse{State: tfsdk.State{Schema: st.Schema, Raw: value(t, typ, map[string]any{"name": "small", "id": "small"})}}
	r.Read(ctx, resource.ReadRequest{State: resp.State}, resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("no error")
	}
	e := resp.Diagnostics.Errors()[0]
	if e.Summary() != "Reading compute_flavor: Compute answered 401 Unauthorized" || !strings.Contains(e.Detail(), "Solution: do it right") ||
		!strings.Contains(e.Detail(), "GET /apis/compute.infrapi.io/v1/flavors/small") {
		t.Errorf("diagnostic: %s / %s", e.Summary(), e.Detail())
	}
}

// A key the API answers is the state's; a key, or any attribute of a
// resource without a PUT, replaces it; a stable one keeps its state.
func TestResourceSchema(t *testing.T) {
	ctx := context.Background()
	r := runtime.NewResource("compute", def(t, "vm"), nil)
	resp := &resource.SchemaResponse{}
	r.Schema(ctx, resource.SchemaRequest{}, resp)
	for name, want := range map[string]struct{ required, computed bool }{
		"namespace": {true, false}, "name": {true, false}, "size": {false, false}, "metadata": {false, true}, "id": {false, true},
	} {
		a, ok := resp.Schema.Attributes[name]
		if !ok {
			t.Errorf("no %s", name)
			continue
		}
		if a.IsRequired() != want.required || a.IsComputed() != want.computed {
			t.Errorf("%s: required %t, computed %t", name, a.IsRequired(), a.IsComputed())
		}
	}
}

func TestDataSource(t *testing.T) {
	ctx := context.Background()
	f, srv := newFakeCompute(t)
	f.objects["/apis/compute.infrapi.io/v1/namespaces/acme/vms/web-1"] = map[string]any{"name": "web-1", "size": "medium", "cpus": 2,
		"metadata": map[string]any{"created_at": "2026-11-26T10:00:00Z"}}
	var d runtime.DataSource
	for _, x := range computetest.DataSources {
		if x.Type == "vm" {
			d = x
		}
	}
	s := runtime.NewDataSource("compute", d, client(t, srv.URL, "secret"))
	meta := &datasource.MetadataResponse{}
	s.Metadata(ctx, datasource.MetadataRequest{}, meta)
	if meta.TypeName != "compute_vm" {
		t.Errorf("type name %q", meta.TypeName)
	}
	sresp := &datasource.SchemaResponse{}
	s.Schema(ctx, datasource.SchemaRequest{}, sresp)
	typ := sresp.Schema.Type().TerraformType(ctx)
	config := tfsdk.Config{Schema: sresp.Schema, Raw: value(t, typ, map[string]any{"namespace": "acme", "name": "web-1"})}
	resp := &datasource.ReadResponse{State: tfsdk.State{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, nil)}}
	s.Read(ctx, datasource.ReadRequest{Config: config}, resp)
	noErrors(t, "read", resp.Diagnostics)
	if attr(t, resp.State.Raw, "size") != "medium" || attr(t, resp.State.Raw, "namespace") != "acme" {
		t.Errorf("state: %v", resp.State.Raw)
	}
	config.Raw = value(t, typ, map[string]any{"namespace": "acme", "name": "web-2"})
	resp = &datasource.ReadResponse{State: tfsdk.State{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, nil)}}
	s.Read(ctx, datasource.ReadRequest{Config: config}, resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Summary(), "Reading data compute_vm: Compute answered 404") {
		t.Errorf("a vm missing: %v", resp.Diagnostics)
	}
}

func testProvider(discover func(context.Context, *runtime.Client) error) provider.Provider {
	return runtime.New(runtime.Provider{
		Name: "compute", Product: "Compute", Env: "COMPUTE", Version: "0.1.2", Description: "Manage compute.",
		URLExample: "https://compute.example.com", URLNote: "Its gateway's.", Roots: computetest.Roots, Discover: discover,
		Resources: computetest.Resources, DataSources: computetest.DataSources,
	})()
}

// configure runs the provider's Configure with vals.
func configure(t *testing.T, p provider.Provider, tv string, vals map[string]any) *provider.ConfigureResponse {
	t.Helper()
	ctx := context.Background()
	sresp := &provider.SchemaResponse{}
	p.Schema(ctx, provider.SchemaRequest{}, sresp)
	typ := sresp.Schema.Type().TerraformType(ctx)
	resp := &provider.ConfigureResponse{}
	p.Configure(ctx, provider.ConfigureRequest{TerraformVersion: tv, Config: tfsdk.Config{Schema: sresp.Schema, Raw: value(t, typ, vals)}}, resp)
	return resp
}

// The provider: its configuration, from attributes or the environment, its
// client handed to the resources, its User-Agent.
func TestProvider(t *testing.T) {
	ctx := context.Background()
	f, srv := newFakeCompute(t)
	p := testProvider(nil)

	meta := &provider.MetadataResponse{}
	p.Metadata(ctx, provider.MetadataRequest{}, meta)
	if meta.TypeName != "compute" || meta.Version != "0.1.2" {
		t.Errorf("metadata %+v", meta)
	}
	sresp := &provider.SchemaResponse{}
	p.Schema(ctx, provider.SchemaRequest{}, sresp)
	for name, want := range map[string]string{ //#nosec G101 -- descriptions, no credentials
		"url":     "Compute's URL, `https://compute.example.com`; `COMPUTE_URL` when unset. Its gateway's.",
		"ca_cert": "`COMPUTE_CA_CERT`", "token_file": "`COMPUTE_TOKEN_FILE`"} {
		if got := sresp.Schema.Attributes[name].GetMarkdownDescription(); !strings.Contains(got, want) {
			t.Errorf("%s: %q", name, got)
		}
	}
	if n := len(p.Resources(ctx)); n != len(computetest.Resources) {
		t.Errorf("%d resources", n)
	}
	if n := len(p.DataSources(ctx)); n != len(computetest.DataSources) {
		t.Errorf("%d data sources", n)
	}

	if resp := configure(t, p, "", map[string]any{}); !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != "No Compute URL" {
		t.Errorf("no url: %v", resp.Diagnostics)
	}

	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COMPUTE_URL", srv.URL)
	t.Setenv("COMPUTE_TOKEN_FILE", token)
	resp := configure(t, p, "1.9.0", map[string]any{})
	noErrors(t, "configure", resp.Diagnostics)
	c, ok := resp.ResourceData.(*runtime.Client)
	if !ok || resp.DataSourceData != resp.ResourceData {
		t.Fatalf("provider data %T", resp.ResourceData)
	}

	// the resource the provider made, configured with its client
	r := p.Resources(ctx)[0]()
	r.(resource.ResourceWithConfigure).Configure(ctx, resource.ConfigureRequest{ProviderData: c}, &resource.ConfigureResponse{})
	st, typ := resourceSchema(t, r)
	cresp := &resource.CreateResponse{State: st}
	r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan{Schema: st.Schema, Raw: value(t, typ, map[string]any{"namespace": "acme", "name": "web-1",
		"id": nil, "metadata": nil})}}, cresp)
	noErrors(t, "create", cresp.Diagnostics)
	if got := f.agents[len(f.agents)-1]; got != "terraform-provider-compute/0.1.2 Terraform/1.9.0" {
		t.Errorf("User-Agent %q", got)
	}

	if resp := configure(t, p, "", map[string]any{"token_file": filepath.Join(t.TempDir(), "none")}); !resp.Diagnostics.HasError() {
		t.Error("a token file missing: no error")
	}
	if resp := configure(t, p, "", map[string]any{"url": "compute.example.com"}); !resp.Diagnostics.HasError() {
		t.Error("an url without its scheme: no error")
	}
	if resp := configure(t, testProvider(func(context.Context, *runtime.Client) error { return errors.New("not there") }), "", map[string]any{}); !resp.Diagnostics.HasError() ||
		resp.Diagnostics.Errors()[0].Summary() != "Connecting to Compute" {
		t.Errorf("discovery failing: %v", resp.Diagnostics)
	}

	// the wrong provider data, and none yet
	cr := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(ctx, resource.ConfigureRequest{ProviderData: "nope"}, cr)
	if !cr.Diagnostics.HasError() {
		t.Error("a resource given the wrong data: no error")
	}
	r.(resource.ResourceWithConfigure).Configure(ctx, resource.ConfigureRequest{}, cr)
	ds := p.DataSources(ctx)[0]()
	dr := &datasource.ConfigureResponse{}
	ds.(datasource.DataSourceWithConfigure).Configure(ctx, datasource.ConfigureRequest{ProviderData: 1}, dr)
	if !dr.Diagnostics.HasError() {
		t.Error("a data source given the wrong data: no error")
	}
	ds.(datasource.DataSourceWithConfigure).Configure(ctx, datasource.ConfigureRequest{}, dr)
}

func TestUserAgent(t *testing.T) {
	if got := runtime.UserAgent("kayra", "0.1.2", "1.9.0"); got != "terraform-provider-kayra/0.1.2 Terraform/1.9.0" {
		t.Errorf("UserAgent = %q", got)
	}
	if got := runtime.UserAgent("kayra", "dev", ""); got != "terraform-provider-kayra/dev" {
		t.Errorf("without the tool's version: %q", got)
	}
}

func TestNewClient_refuses(t *testing.T) {
	for _, url := range []string{"", "compute.example.com", "ftp://compute.example.com"} {
		if _, err := runtime.NewClient(runtime.Connection{URL: url}); err == nil {
			t.Errorf("%q: no error", url)
		}
	}
	if _, err := runtime.NewClient(runtime.Connection{URL: "https://compute.example.com", CACertFile: filepath.Join(t.TempDir(), "none.pem")}); err == nil {
		t.Error("a CA file missing: no error")
	}
}

// An API behind a CA of its own: CACert, or CACertFile, is what its
// certificate is checked against.
func TestClient_ca(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }))
	defer srv.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, ca, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, conn := range map[string]runtime.Connection{
		"ca_cert": {URL: srv.URL, CACert: ca}, "ca_cert_file": {URL: srv.URL, CACertFile: file},
	} {
		c, err := runtime.NewClient(conn)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Do(ctx, http.MethodGet, "/", nil, nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	c, err := runtime.NewClient(runtime.Connection{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Do(ctx, http.MethodGet, "/", nil, nil); err == nil {
		t.Error("an unknown CA: no error")
	}
}

// A read the API answers 503 is sent again; a create is not.
func TestClient_retries(t *testing.T) {
	var gets, posts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if gets++; gets == 1 {
				problem(w, http.StatusServiceUnavailable, "Service Unavailable", "restarting")
				return
			}
			_, _ = w.Write([]byte(`{"name": "web-1"}`))
			return
		}
		posts++
		problem(w, http.StatusServiceUnavailable, "Service Unavailable", "restarting")
	}))
	defer srv.Close()
	ctx := context.Background()
	c := client(t, srv.URL, "")
	var out map[string]any
	if err := c.Do(ctx, http.MethodGet, "/x", nil, &out); err != nil || out["name"] != "web-1" || gets != 2 {
		t.Errorf("GET: %v, %v, %d requests", err, out, gets)
	}
	err := c.Do(ctx, http.MethodPost, "/x", map[string]any{"name": "web-1"}, nil)
	var e *runtime.APIError
	if !errors.As(err, &e) || e.Problem.Status != http.StatusServiceUnavailable || posts != 1 || errors.Is(err, runtime.ErrNotFound) {
		t.Errorf("POST: %v, %d requests", err, posts)
	}
	if !strings.Contains(err.Error(), "POST /x: 503 Service Unavailable: restarting (do it right)") {
		t.Errorf("error %q", err)
	}
}

// What the client cannot send or read is an error, not a panic.
func TestClient_errors(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/text":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte("taken"))
		default:
			_, _ = w.Write([]byte("not json"))
		}
	}))
	defer srv.Close()
	c := client(t, srv.URL, "")
	if c.URL() != srv.URL {
		t.Errorf("URL %q", c.URL())
	}
	var e *runtime.APIError
	if err := c.Do(ctx, http.MethodGet, "/text", nil, nil); !errors.As(err, &e) || e.Problem.Title != "Conflict" || e.Problem.Detail != "taken" {
		t.Errorf("a text answer: %v", err)
	}
	var out map[string]any
	if err := c.Do(ctx, http.MethodGet, "/json", nil, &out); err == nil {
		t.Error("an answer not JSON: no error")
	}
	if err := c.Do(ctx, "OPTIONS", "/json", nil, nil); err == nil {
		t.Error("OPTIONS: no error")
	}
	if err := c.Do(ctx, http.MethodPost, "/json", map[string]any{"bad": func() {}}, nil); err == nil {
		t.Error("a body not JSON: no error")
	}
	if _, err := c.Path("storage", "/buckets", nil); err == nil {
		t.Error("a group without a root: no error")
	}
	if _, err := c.Path("compute", "/namespaces/{namespace}/vms", map[string]string{}); err == nil {
		t.Error("a path's attribute unknown: no error")
	}
	if p, err := c.Path("compute", "/namespaces/{namespace}/vms/{name}", map[string]string{"namespace": "acme", "name": "a/b"}); err != nil ||
		p != "/apis/compute.infrapi.io/v1/namespaces/acme/vms/a%2Fb" {
		t.Errorf("Path: %q, %v", p, err)
	}
}
