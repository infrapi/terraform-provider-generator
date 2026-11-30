package runtime

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// A metadata's plan keeps its namespace (a default) and created_at
// (stable), and leaves updated_at, which every write changes, unknown.
func TestKeepObject(t *testing.T) {
	ctx := context.Background()
	fields := []Field{
		{Attr: "namespace", Kind: String, Default: true},
		{Attr: "created_at", Kind: String, ReadOnly: true, Stable: true},
		{Attr: "updated_at", Kind: String, ReadOnly: true},
	}
	attrTypes := map[string]attr.Type{"namespace": types.StringType, "created_at": types.StringType, "updated_at": types.StringType}
	state := types.ObjectValueMust(attrTypes, map[string]attr.Value{
		"namespace":  types.StringValue("acme"),
		"created_at": types.StringValue("2026-11-30T10:00:00Z"),
		"updated_at": types.StringValue("2026-11-30T10:00:00Z"),
	})

	req := planmodifier.ObjectRequest{StateValue: state, PlanValue: types.ObjectUnknown(attrTypes), ConfigValue: types.ObjectNull(attrTypes)}
	resp := &planmodifier.ObjectResponse{PlanValue: req.PlanValue}
	keepObject{fields: fields}.PlanModifyObject(ctx, req, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	got := resp.PlanValue.Attributes()
	if got["namespace"].(types.String).ValueString() != "acme" || got["created_at"].(types.String).ValueString() != "2026-11-30T10:00:00Z" {
		t.Errorf("plan %v: want the state's namespace and created_at", got)
	}
	if !got["updated_at"].IsUnknown() {
		t.Errorf("plan updated_at = %v, want unknown", got["updated_at"])
	}

	// A plan the configuration sets is left as it is.
	known := types.ObjectValueMust(attrTypes, map[string]attr.Value{
		"namespace": types.StringValue("core"), "created_at": types.StringUnknown(), "updated_at": types.StringUnknown(),
	})
	req.PlanValue, resp.PlanValue = known, known
	keepObject{fields: fields}.PlanModifyObject(ctx, req, resp)
	if !resp.PlanValue.Equal(known) {
		t.Errorf("plan %v, want the configuration's %v", resp.PlanValue, known)
	}
}
