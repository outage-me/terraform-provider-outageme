package provider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// outageme_secret (#303): a write-only org secret that checks use by NAME (auth.secret,
// {{secret.NAME}} in headers and the body). The API never returns the value, so the
// configured value is kept in state and a change to it is a PUT.

func NewSecretResource() resource.Resource { return &secretResource{} }

var _ resource.ResourceWithImportState = &secretResource{}

type secretResource struct{ c *Client }

type secretModel struct {
	ID    types.String `tfsdk:"id"`
	Name  types.String `tfsdk:"name"`
	Value types.String `tfsdk:"value"`
}

func (r *secretResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_secret"
}

func (r *secretResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A write-only organization secret (Team plan) that checks use by name: auth.secret or {{secret.NAME}} in headers and the body. The API never returns the value: Terraform keeps the configured value in state (mark your state as sensitive) and can't see a change made in the app.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, Description: "The name."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replaceStr,
				Description: "A letter, then letters, digits or _ (up to 64). Changing it replaces the secret."},
			"value": schema.StringAttribute{Required: true, Sensitive: true,
				Description: "4-4096 characters, one line. Changing it updates the secret in place; checks use the new value on their next run."},
		},
	}
}

func (r *secretResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.c = configureClient(req, resp)
}

func secretPath(name string) string { return "/v1/monitor/secrets/" + url.PathEscape(name) }

func putSecret(ctx context.Context, c *Client, name, value string) error {
	return c.do(ctx, "PUT", secretPath(name), map[string]any{"value": value}, nil)
}

// secretExists reports whether the org has a secret by that name (names only are listed).
func secretExists(ctx context.Context, c *Client, name string) (bool, error) {
	var out struct {
		Secrets []map[string]any `json:"secrets"`
	}
	if err := c.do(ctx, "GET", "/v1/monitor/secrets", nil, &out); err != nil {
		return false, err
	}
	for _, s := range out.Secrets {
		if s["name"] == name {
			return true, nil
		}
	}
	return false, nil
}

// errSecretInUse: DELETE answers 409 while a check still names the secret.
var errSecretInUse = errors.New("a check still uses this secret")

func deleteSecret(ctx context.Context, c *Client, name string) error {
	err := c.do(ctx, "DELETE", secretPath(name), nil, nil)
	var e *APIError
	if errors.As(err, &e) && e.Status == 409 {
		return fmt.Errorf("%w: %v", errSecretInUse, err)
	}
	if IsNotFound(err) {
		return nil
	}
	return err
}

func (r *secretResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m secretModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := putSecret(ctx, r.c, m.Name.ValueString(), m.Value.ValueString()); err != nil {
		resp.Diagnostics.AddError("Creating the secret failed", err.Error())
		return
	}
	m.ID = m.Name
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *secretResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m secretModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ok, err := secretExists(ctx, r.c, m.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Reading the secret failed", err.Error())
		return
	}
	if !ok {
		resp.State.RemoveResource(ctx)
		return
	}
	m.ID = m.Name // the value can't be read: keep what state has
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *secretResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m secretModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := putSecret(ctx, r.c, m.Name.ValueString(), m.Value.ValueString()); err != nil {
		resp.Diagnostics.AddError("Updating the secret failed", err.Error())
		return
	}
	m.ID = m.Name
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *secretResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m secretModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := deleteSecret(ctx, r.c, m.Name.ValueString()); err != nil {
		if errors.Is(err, errSecretInUse) {
			resp.Diagnostics.AddError("Deleting the secret failed: a check still uses this secret",
				strings.TrimSuffix(err.Error(), ".")+". Reference outageme_secret.<name>.name from those checks (not the literal name), so Terraform changes them first.")
			return
		}
		resp.Diagnostics.AddError("Deleting the secret failed", err.Error())
	}
}

// ImportState takes the secret's name. The value stays unknown to Terraform until the
// next apply writes the configured one.
func (r *secretResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
}
