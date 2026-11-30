package runtime

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
)

// apiDataSource reads one of an API's objects: d says which.
type apiDataSource struct {
	name   string // <provider>_<Type>
	d      DataSource
	client *Client
}

var _ datasource.DataSourceWithConfigure = (*apiDataSource)(nil)

// NewDataSource is d as the provider's data source, provider_<d.Type>,
// calling c; a nil c is set by the provider's Configure.
func NewDataSource(provider string, d DataSource, c *Client) datasource.DataSource {
	return &apiDataSource{name: provider + "_" + d.Type, d: d, client: c}
}

// DataSources are defs as the provider's data sources.
func DataSources(provider string, defs []DataSource) []func() datasource.DataSource {
	var out []func() datasource.DataSource
	for _, d := range defs {
		out = append(out, func() datasource.DataSource { return NewDataSource(provider, d, nil) })
	}
	return out
}

func (s *apiDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = s.name
}

func (s *apiDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dataSourceSchema(s.d)
}

func (s *apiDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	c, err := clientOf(req.ProviderData)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected provider data", err.Error())
		return
	}
	if c != nil {
		s.client = c
	}
}

func (s *apiDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	attrs, err := paths(req.Config.Raw)
	if err == nil {
		var p string
		if p, err = s.client.Path(s.d.API, s.d.Path, attrs); err == nil {
			var out map[string]any
			if err = s.client.Do(ctx, http.MethodGet, p, nil, &out); err == nil {
				resp.State.Raw, err = state(s.d.Fields, out, req.Config.Raw)
			}
		}
	}
	AddError(&resp.Diagnostics, "Reading data "+s.name, err)
}
