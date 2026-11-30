package runtime

import (
	"context"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Provider is an InfraPI API's provider: its resources and data sources,
// and the configuration every InfraPI provider has, each attribute also
// read from <Env>_<ATTRIBUTE> when unset: url, token, token_file, ca_cert,
// ca_cert_file.
type Provider struct {
	// Name is the provider's, its resources' prefix: compute, compute_vm.
	Name string
	// Product names the API in descriptions and errors: Compute.
	Product string
	// Env is the environment variables' prefix: COMPUTE, COMPUTE_URL.
	Env string
	// Version is the provider's, in its User-Agent.
	Version     string
	Description string
	// URLExample is the url's example: https://compute.example.com.
	URLExample string
	// URLNote follows the url's description: how the roots are found.
	URLNote string
	// Roots are the groups' roots, by key (Resource.API).
	Roots map[string]string
	// Discover, when set, runs once the client is built, before any
	// request of a resource's: Kayra's /.well-known/kayra.json, say,
	// setting c.Roots.
	Discover func(ctx context.Context, c *Client) error
	// Resources and DataSources are the generator's; Extra are data
	// sources written by hand, calling the provider's *Client.
	Resources   []Resource
	DataSources []DataSource
	Extra       []func() datasource.DataSource
}

type apiProvider struct{ p Provider }

var _ provider.Provider = (*apiProvider)(nil)

// New is p, for providerserver.Serve.
func New(p Provider) func() provider.Provider {
	return func() provider.Provider { return &apiProvider{p: p} }
}

type config struct {
	URL        types.String `tfsdk:"url"`
	Token      types.String `tfsdk:"token"`
	TokenFile  types.String `tfsdk:"token_file"`
	CACert     types.String `tfsdk:"ca_cert"`
	CACertFile types.String `tfsdk:"ca_cert_file"`
}

func (a *apiProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName, resp.Version = a.p.Name, a.p.Version
}

func (a *apiProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	p := a.p
	url := p.Product + "'s URL, `" + p.URLExample + "`; `" + p.Env + "_URL` when unset."
	if p.URLNote != "" {
		url += " " + p.URLNote
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: p.Description,
		Attributes: map[string]schema.Attribute{
			"url": schema.StringAttribute{Optional: true, MarkdownDescription: url},
			"token": schema.StringAttribute{Optional: true, Sensitive: true,
				MarkdownDescription: "A token of Kayra's: a personal access token, or a service account's; `" + p.Env + "_TOKEN` when unset."},
			"token_file": schema.StringAttribute{Optional: true,
				MarkdownDescription: "A file holding the token, read at each run; `" + p.Env + "_TOKEN_FILE` when unset. `token` wins."},
			"ca_cert": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The CA, PEM, that " + p.Product + "'s certificate is checked against, instead of the system's; `" + p.Env + "_CA_CERT` when unset."},
			"ca_cert_file": schema.StringAttribute{Optional: true,
				MarkdownDescription: "A file holding that CA, PEM; `" + p.Env + "_CA_CERT_FILE` when unset. `ca_cert` wins."},
		},
	}
}

func (a *apiProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	p := a.p
	var c config
	resp.Diagnostics.Append(req.Config.Get(ctx, &c)...)
	if resp.Diagnostics.HasError() {
		return
	}
	or := func(v types.String, env string) string {
		if !v.IsNull() && !v.IsUnknown() && v.ValueString() != "" {
			return v.ValueString()
		}
		return os.Getenv(p.Env + "_" + env)
	}
	url, token := or(c.URL, "URL"), or(c.Token, "TOKEN")
	if url == "" {
		resp.Diagnostics.AddError("No "+p.Product+" URL", "Set url in the provider's configuration, or "+p.Env+"_URL.")
		return
	}
	if file := or(c.TokenFile, "TOKEN_FILE"); token == "" && file != "" {
		data, err := os.ReadFile(file) //#nosec G304 G703 -- the file the configuration names
		if err != nil {
			resp.Diagnostics.AddError("Reading the token file", err.Error())
			return
		}
		token = strings.TrimSpace(string(data))
	}
	// the API's logs tell the provider and the tool running it, at their
	// versions; OpenTofu gives its own version under Terraform's field
	cl, err := NewClient(Connection{
		URL: url, Token: token, UserAgent: UserAgent(p.Name, p.Version, req.TerraformVersion),
		CACert: []byte(or(c.CACert, "CA_CERT")), CACertFile: or(c.CACertFile, "CA_CERT_FILE"),
		Product: p.Product, Roots: p.Roots,
	})
	if err == nil && p.Discover != nil {
		err = p.Discover(ctx, cl)
	}
	if err != nil {
		resp.Diagnostics.AddError("Connecting to "+p.Product, err.Error())
		return
	}
	resp.ResourceData, resp.DataSourceData = cl, cl
}

func (a *apiProvider) Resources(context.Context) []func() resource.Resource {
	return Resources(a.p.Name, a.p.Resources)
}

func (a *apiProvider) DataSources(context.Context) []func() datasource.DataSource {
	return append(DataSources(a.p.Name, a.p.DataSources), a.p.Extra...)
}

// UserAgent is a provider's User-Agent, two product tokens (RFC 9110):
// terraform-provider-compute/0.1.2 Terraform/1.9.0, the second left out
// when the tool's version is not known.
func UserAgent(name, version, toolVersion string) string {
	ua := "terraform-provider-" + name + "/" + version
	if toolVersion != "" {
		ua += " Terraform/" + toolVersion
	}
	return ua
}
