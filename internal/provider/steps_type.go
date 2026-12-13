package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/attr/xattr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// The steps of an api check (#302) are a JSON string (users write jsonencode([...])); so are
// a browser transaction's (#226, canonBrowserStep in check_v07.go: told apart by their
// "action" keys, which api steps never have). The
// API stores a cleaned copy: defaults filled in (method GET, headers {}, follow false…),
// statuses sorted, and derived keys added (host, secret_refs, auth.token_host). Two values
// are equal when their canonical forms are, so neither key order, whitespace nor those
// server-side additions ever show as a diff.

const maxSteps = 10

type stepsType struct{ basetypes.StringType }

var _ basetypes.StringTypable = stepsType{}

func (t stepsType) String() string { return "provider.stepsType" }

func (t stepsType) Equal(o attr.Type) bool {
	_, ok := o.(stepsType)
	return ok
}

func (t stepsType) ValueType(context.Context) attr.Value { return stepsValue{} }

func (t stepsType) ValueFromString(_ context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return stepsValue{StringValue: in}, nil
}

func (t stepsType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	v, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, err
	}
	s, ok := v.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type %T", v)
	}
	return stepsValue{StringValue: s}, nil
}

type stepsValue struct{ basetypes.StringValue }

var (
	_ basetypes.StringValuableWithSemanticEquals = stepsValue{}
	_ xattr.ValidateableAttribute                = stepsValue{}
)

func stepsNull() stepsValue { return stepsValue{StringValue: types.StringNull()} }

func (v stepsValue) Type(context.Context) attr.Type { return stepsType{} }

func (v stepsValue) Equal(o attr.Value) bool {
	ov, ok := o.(stepsValue)
	return ok && v.StringValue.Equal(ov.StringValue)
}

func (v stepsValue) StringSemanticEquals(_ context.Context, nv basetypes.StringValuable) (bool, diag.Diagnostics) {
	o, ok := nv.(stepsValue)
	if !ok || v.IsNull() || v.IsUnknown() || o.IsNull() || o.IsUnknown() {
		return false, nil
	}
	a, errA := canonicalSteps(v.ValueString())
	b, errB := canonicalSteps(o.ValueString())
	return errA == nil && errB == nil && a == b, nil
}

func (v stepsValue) ValidateAttribute(_ context.Context, req xattr.ValidateAttributeRequest, resp *xattr.ValidateAttributeResponse) {
	if v.IsNull() || v.IsUnknown() {
		return
	}
	if _, err := parseSteps(v.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid steps", err.Error())
	}
}

// parseSteps checks the shape only; the API validates the content.
func parseSteps(s string) ([]any, error) {
	var raw any
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return nil, fmt.Errorf("steps must be JSON (use jsonencode([...])): %v", err)
	}
	list, ok := raw.([]any)
	limit := maxSteps
	if ok && isBrowserSteps(list) {
		limit = maxBrowserSteps
	}
	if !ok || len(list) == 0 || len(list) > limit {
		return nil, fmt.Errorf("steps is a list of 1 to %d step objects (api: 1 to %d, browser: 1 to %d)", limit, maxSteps, maxBrowserSteps)
	}
	for i, st := range list {
		if _, ok := st.(map[string]any); !ok {
			return nil, fmt.Errorf("step %d is not an object", i+1)
		}
	}
	return list, nil
}

// canonicalSteps is the compact JSON of the steps as the API stores them, minus the keys
// it derives. Keys come out sorted (encoding/json sorts map keys).
func canonicalSteps(s string) (string, error) {
	list, err := parseSteps(s)
	if err != nil {
		return "", err
	}
	return canonicalJSON(list), nil
}

func canonicalJSON(list []any) string {
	out := make([]any, 0, len(list))
	browser := isBrowserSteps(list)
	for _, st := range list {
		m, _ := st.(map[string]any)
		if browser {
			out = append(out, canonBrowserStep(m))
		} else {
			out = append(out, canonStep(m))
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// pyStr is Python's str(x or "") for a decoded JSON value.
func pyStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return ""
	case float64:
		if x == 0 {
			return ""
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// pyTruthy is Python's bool(x) for a decoded JSON value.
func pyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

func pyInt(v any) float64 {
	switch x := v.(type) {
	case float64:
		return float64(int64(x))
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return float64(n)
		}
	}
	return 0
}

// canonStatuses mirrors model._statuses: unique, sorted, at most 10.
func canonStatuses(v any) []int {
	var items []string
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			items = append(items, strings.TrimSpace(pyStr(it)))
		}
	case string:
		items = strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
	}
	seen := map[int]bool{}
	var out []int
	for _, it := range items {
		if n, err := strconv.Atoi(it); err == nil && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Ints(out)
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

func canonStep(st map[string]any) map[string]any {
	out := map[string]any{"url": strings.TrimSpace(pyStr(st["url"]))}
	if n := strings.TrimSpace(pyStr(st["name"])); n != "" {
		out["name"] = n
	}
	if m := strings.ToUpper(pyStr(st["method"])); m != "" && m != "GET" {
		out["method"] = m
	}
	if h, ok := st["headers"].(map[string]any); ok && len(h) > 0 {
		hh := map[string]any{}
		for k, v := range h {
			if s, ok := v.(string); ok {
				hh[strings.TrimSpace(k)] = s
			} else {
				hh[strings.TrimSpace(k)] = pyStr(v)
			}
		}
		out["headers"] = hh
	}
	if b := pyStr(st["body"]); b != "" {
		out["body"] = b
	}
	if e := canonStatuses(st["expect"]); len(e) > 0 {
		out["expect"] = e
	}
	if n := pyInt(st["max_ms"]); n != 0 {
		out["max_ms"] = n
	}
	if pyTruthy(st["follow"]) {
		out["follow"] = true
	}
	if a := canonAuth(st["auth"]); a != nil {
		out["auth"] = a
	}
	schema := st["schema"]
	if s, ok := schema.(string); ok && s != "" {
		var parsed any
		if json.Unmarshal([]byte(s), &parsed) == nil {
			schema = parsed
		}
	}
	if pyTruthy(schema) {
		out["schema"] = schema
	}
	if as := canonAsserts(st["assert"]); len(as) > 0 {
		out["assert"] = as
	}
	if list, ok := st["extract"].([]any); ok {
		var xs []any
		for _, it := range list {
			x, _ := it.(map[string]any)
			from := pyStr(x["from"])
			if from == "" {
				from = "json"
			}
			cx := map[string]any{"name": strings.TrimSpace(pyStr(x["name"])), "from": from}
			switch from {
			case "json":
				cx["path"] = strings.TrimSpace(pyStr(x["path"]))
			case "header":
				cx["header"] = strings.TrimSpace(pyStr(x["header"]))
			default:
				cx["pattern"] = pyStr(x["pattern"])
			}
			xs = append(xs, cx)
		}
		if len(xs) > 0 {
			out["extract"] = xs
		}
	}
	return out
}

// canonAsserts mirrors the assertion part of model._step: source defaults to json, path
// or header trimmed, no value for exists/absent (or when null).
func canonAsserts(v any) []any {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	var as []any
	for _, it := range list {
		a, _ := it.(map[string]any)
		src, op := pyStr(a["source"]), pyStr(a["op"])
		if src == "" {
			src = "json"
		}
		ca := map[string]any{"source": src, "op": op}
		switch src {
		case "json":
			ca["path"] = strings.TrimSpace(pyStr(a["path"]))
		case "header":
			ca["header"] = strings.TrimSpace(pyStr(a["header"]))
		}
		if op != "exists" && op != "absent" && a["value"] != nil {
			ca["value"] = a["value"]
		}
		as = append(as, ca)
	}
	return as
}

// authFields: the fields each auth kind keeps (model._auth); the API drops the others.
var authFields = map[string][]string{
	"bearer": {},
	"header": {"header"},
	"basic":  {"username"},
	"oauth2": {"token_url", "client_id", "scope", "audience", "client_auth"},
	"hmac":   {"header", "algo", "encoding", "template", "prefix", "timestamp_header"},
}

// authDefaults: what the API stores when a field is left out.
var authDefaults = map[string]map[string]string{
	"oauth2": {"client_auth": "post"},
	"hmac":   {"header": "X-Signature", "algo": "sha256", "encoding": "hex", "template": "{timestamp}.{body}"},
}

// canonAuth is an auth object as the API stores it, without the derived token_host and
// without empty optional strings.
func canonAuth(v any) map[string]any {
	a, ok := v.(map[string]any)
	if !ok || len(a) == 0 {
		return nil
	}
	kind := pyStr(a["kind"])
	out := map[string]any{"kind": kind, "secret": strings.TrimSpace(pyStr(a["secret"]))}
	for _, f := range authFields[kind] {
		s := pyStr(a[f])
		switch f {
		case "header", "timestamp_header":
			s = strings.TrimSpace(s)
		case "algo":
			s = strings.ToLower(s)
		}
		if s == "" {
			s = authDefaults[kind][f]
		}
		if s != "" {
			out[f] = s
		}
	}
	return out
}
