package runtime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// apiResource is one of an API's objects as a Terraform resource: d says
// which, and how its attributes map to its contract's schema.
type apiResource struct {
	name   string // <provider>_<Type>
	d      Resource
	client *Client
}

var (
	_ resource.ResourceWithConfigure   = (*apiResource)(nil)
	_ resource.ResourceWithImportState = (*apiResource)(nil)
)

// NewResource is d as the provider's resource, provider_<d.Type>, calling
// c; a nil c is set by the provider's Configure.
func NewResource(provider string, d Resource, c *Client) resource.Resource {
	return &apiResource{name: provider + "_" + d.Type, d: d, client: c}
}

// Resources are defs as the provider's resources.
func Resources(provider string, defs []Resource) []func() resource.Resource {
	var out []func() resource.Resource
	for _, d := range defs {
		out = append(out, func() resource.Resource { return NewResource(provider, d, nil) })
	}
	return out
}

func (r *apiResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = r.name
}

func (r *apiResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = resourceSchema(r.d)
}

func (r *apiResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	c, err := clientOf(req.ProviderData)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected provider data", err.Error())
		return
	}
	if c != nil {
		r.client = c
	}
}

// clientOf is the provider's data, its client: nil before its Configure.
func clientOf(data any) (*Client, error) {
	if data == nil {
		return nil, nil
	}
	c, ok := data.(*Client)
	if !ok {
		return nil, fmt.Errorf("%T, not the provider's client", data)
	}
	return c, nil
}

// paths are v's attributes the paths name: its keys and path parameters.
func paths(v tftypes.Value) (map[string]string, error) {
	attrs, err := objectAttrs(v)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for name, a := range attrs {
		if !a.Type().Is(tftypes.String) || !a.IsKnown() || a.IsNull() {
			continue
		}
		var s string
		if err := a.As(&s); err != nil {
			return nil, err
		}
		out[name] = s
	}
	return out, nil
}

// answer turns the API's object, m, into the state, prior the plan or the
// state it answers, its id from its keys.
func (r *apiResource) answer(m map[string]any, prior tftypes.Value) (tftypes.Value, error) {
	fields := r.d.Fields
	v, err := state(fields, m, prior)
	if err != nil {
		return v, err
	}
	if hasField(fields, "id") {
		return v, nil
	}
	attrs, err := objectAttrs(v)
	if err != nil {
		return v, err
	}
	id, err := keysID(r.d.Keys, attrs)
	if err != nil {
		return v, err
	}
	attrs["id"] = tftypes.NewValue(tftypes.String, id)
	return tftypes.NewValue(objectType(r.d.AllFields()), attrs), nil
}

func (r *apiResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	in, err := body(r.d.Fields, req.Plan.Raw)
	if err == nil {
		var p string
		var attrs map[string]string
		if attrs, err = paths(req.Plan.Raw); err == nil {
			p, err = r.client.Path(r.d.API, r.d.Collection, attrs)
		}
		if err == nil {
			var out map[string]any
			if err = r.client.Do(ctx, http.MethodPost, p, in, &out); err == nil {
				resp.State.Raw, err = r.answer(out, req.Plan.Raw)
			}
		}
	}
	AddError(&resp.Diagnostics, "Creating "+r.name, err)
}

func (r *apiResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	attrs, err := paths(req.State.Raw)
	if err == nil {
		var p string
		if p, err = r.client.Path(r.d.API, r.d.Item, attrs); err == nil {
			var out map[string]any
			err = r.client.Do(ctx, http.MethodGet, p, nil, &out)
			if errors.Is(err, ErrNotFound) {
				resp.State.RemoveResource(ctx)
				return
			}
			if err == nil {
				resp.State.Raw, err = r.answer(out, req.State.Raw)
			}
		}
	}
	AddError(&resp.Diagnostics, "Reading "+r.name, err)
}

func (r *apiResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !r.d.Updatable {
		resp.Diagnostics.AddError("Updating "+r.name, "the API replaces it: every change replaces it, the plan should have")
		return
	}
	in, err := body(r.d.Fields, req.Plan.Raw)
	if err == nil {
		var attrs map[string]string
		var p string
		if attrs, err = paths(req.State.Raw); err == nil {
			p, err = r.client.Path(r.d.API, r.d.Item, attrs)
		}
		if err == nil {
			var out map[string]any
			if err = r.client.Do(ctx, http.MethodPut, p, in, &out); err == nil {
				resp.State.Raw, err = r.answer(out, req.Plan.Raw)
			}
		}
	}
	AddError(&resp.Diagnostics, "Updating "+r.name, err)
}

func (r *apiResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	attrs, err := paths(req.State.Raw)
	if err == nil {
		var p string
		if p, err = r.client.Path(r.d.API, r.d.Item, attrs); err == nil {
			if err = r.client.Do(ctx, http.MethodDelete, p, nil, nil); errors.Is(err, ErrNotFound) {
				err = nil
			}
		}
	}
	AddError(&resp.Diagnostics, "Deleting "+r.name, err)
}

// ImportState takes the id as its keys joined by /: acme/web-1 for a
// namespace's vm.
func (r *apiResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != len(r.d.Keys) || contains(parts, "") {
		resp.Diagnostics.AddError("Importing "+r.name,
			fmt.Sprintf("id %q: %s", req.ID, strings.Join(r.d.Keys, "/")))
		return
	}
	for i, k := range r.d.Keys {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), parts[i])...)
	}
}

// AddError reports err to diags under summary: an API's problem with its
// solution.
func AddError(diags *diag.Diagnostics, summary string, err error) {
	if err == nil {
		return
	}
	var e *APIError
	if errors.As(err, &e) {
		detail := e.Problem.Detail
		if detail == "" {
			detail = e.Problem.Title
		}
		if e.Problem.Solution != "" {
			detail += "\n\nSolution: " + e.Problem.Solution
		}
		diags.AddError(fmt.Sprintf("%s: %s answered %d %s", summary, e.Product, e.Problem.Status, e.Problem.Title),
			fmt.Sprintf("%s %s\n\n%s", e.Method, e.Path, detail))
		return
	}
	diags.AddError(summary, err.Error())
}
