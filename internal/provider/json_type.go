package provider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/attr/xattr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// jsonType is a JSON string attribute compared by meaning, like stepsType: a webhook
// `event` and an MCP `tool_call.arguments` (kind jsonObject: any JSON object, keys sorted)
// and a `tool_call.assert` list (kind jsonAsserts: the step assertion shape, with the
// defaults the API fills in). Key order, whitespace and those defaults never show as a diff.

const (
	jsonObject  = "object"
	jsonAsserts = "asserts"
)

type jsonType struct {
	basetypes.StringType
	kind string
}

var _ basetypes.StringTypable = jsonType{}

func (t jsonType) String() string { return "provider.jsonType[" + t.kind + "]" }

func (t jsonType) Equal(o attr.Type) bool {
	ot, ok := o.(jsonType)
	return ok && ot.kind == t.kind
}

func (t jsonType) ValueType(context.Context) attr.Value { return jsonValue{kind: t.kind} }

func (t jsonType) ValueFromString(_ context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return jsonValue{StringValue: in, kind: t.kind}, nil
}

func (t jsonType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	v, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, err
	}
	s, ok := v.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type %T", v)
	}
	return jsonValue{StringValue: s, kind: t.kind}, nil
}

type jsonValue struct {
	basetypes.StringValue
	kind string
}

var (
	_ basetypes.StringValuableWithSemanticEquals = jsonValue{}
	_ xattr.ValidateableAttribute                = jsonValue{}
)

func jsonNull(kind string) jsonValue { return jsonValue{StringValue: types.StringNull(), kind: kind} }

func jsonOf(kind, s string) jsonValue {
	return jsonValue{StringValue: types.StringValue(s), kind: kind}
}

func (v jsonValue) Type(context.Context) attr.Type { return jsonType{kind: v.kind} }

func (v jsonValue) Equal(o attr.Value) bool {
	ov, ok := o.(jsonValue)
	return ok && ov.kind == v.kind && v.StringValue.Equal(ov.StringValue)
}

func (v jsonValue) known() bool { return !v.IsNull() && !v.IsUnknown() }

func (v jsonValue) StringSemanticEquals(_ context.Context, nv basetypes.StringValuable) (bool, diag.Diagnostics) {
	o, ok := nv.(jsonValue)
	if !ok || !v.known() || !o.known() {
		return false, nil
	}
	a, errA := canonicalKind(v.kind, v.ValueString())
	b, errB := canonicalKind(o.kind, o.ValueString())
	return errA == nil && errB == nil && a == b, nil
}

func (v jsonValue) ValidateAttribute(_ context.Context, req xattr.ValidateAttributeRequest, resp *xattr.ValidateAttributeResponse) {
	if !v.known() {
		return
	}
	if _, err := parseKind(v.kind, v.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid JSON", err.Error())
	}
}

// parseKind decodes s and checks its shape (an object, or a list of objects).
func parseKind(kind, s string) (any, error) {
	var raw any
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return nil, fmt.Errorf("must be JSON (use jsonencode()): %v", err)
	}
	switch kind {
	case jsonObject:
		if _, ok := raw.(map[string]any); !ok {
			return nil, fmt.Errorf("must be a JSON object (jsonencode({...}))")
		}
	case jsonAsserts:
		list, ok := raw.([]any)
		if !ok {
			return nil, fmt.Errorf("must be a JSON list of assertions (jsonencode([...]))")
		}
		for i, a := range list {
			if _, ok := a.(map[string]any); !ok {
				return nil, fmt.Errorf("assertion %d is not an object", i+1)
			}
		}
	}
	return raw, nil
}

func canonicalKind(kind, s string) (string, error) {
	raw, err := parseKind(kind, s)
	if err != nil {
		return "", err
	}
	return canonOf(kind, raw), nil
}

// canonOf is the compact JSON of a decoded value as the API stores it.
func canonOf(kind string, raw any) string {
	if kind == jsonAsserts {
		as := canonAsserts(raw)
		if as == nil {
			as = []any{}
		}
		raw = as
	}
	b, _ := json.Marshal(raw)
	return string(b)
}

// jsonFromAPI maps a stored JSON value back to state. An empty value (absent, {} or [])
// is null unless the configuration (prior) wrote an equally empty one; a value equal in
// meaning to the prior keeps the configured spelling.
func jsonFromAPI(kind string, stored any, prior jsonValue) jsonValue {
	if stored == nil && kind == jsonObject {
		stored = map[string]any{}
	}
	canon := canonOf(kind, stored)
	if prior.known() {
		if p, err := canonicalKind(kind, prior.ValueString()); err == nil && p == canon {
			return prior
		}
	}
	if canon == "[]" || canon == "{}" {
		return jsonNull(kind)
	}
	return jsonOf(kind, canon)
}
