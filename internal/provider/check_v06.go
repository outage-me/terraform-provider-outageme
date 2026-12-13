package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// v0.6.0: the dns check modes (#298, model._dns_modes and src/monitor/dnscheck.py) and the
// graphql check type (#305, src/monitor/graphqlcheck.py). As in check_types.go, the checks
// below mirror the server's validation so a mistake shows at plan time; the API remains
// the judge.

// ---- dns modes (#298) ----------------------------------------------------------------

// dnsResolvers is dnscheck.RESOLVERS in its order, the order the API stores them in.
var dnsResolvers = []string{"cloudflare", "google", "quad9", "opendns"}

const (
	defaultSigWarnDays = 7
	maxSigWarnDays     = 30
)

func dnsProblems(m *checkModel) []string {
	var out []string
	if known(m.Resolvers) {
		var rs []types.String
		m.Resolvers.ElementsAs(context.Background(), &rs, false)
		all := true
		for _, r := range rs {
			if !known(r) {
				all = false
				continue
			}
			// the API trims and lower-cases; anything else would read back as a diff
			if !contains(dnsResolvers, r.ValueString()) {
				out = append(out, fmt.Sprintf("resolvers: %q is not one of %s", r.ValueString(), strings.Join(dnsResolvers, ", ")))
			}
		}
		if all && len(rs) < 2 {
			out = append(out, "resolvers compares at least 2 of "+strings.Join(dnsResolvers, ", "))
		}
	}
	if known(m.SigWarnDays) {
		if n := m.SigWarnDays.ValueInt64(); n < 1 || n > maxSigWarnDays {
			out = append(out, fmt.Sprintf("sig_warn_days is 1 to %d", maxSigWarnDays))
		}
	}
	if !m.SigWarnDays.IsNull() && !m.DNSSEC.IsUnknown() && !m.DNSSEC.ValueBool() {
		out = append(out, "sig_warn_days needs dnssec = true")
	}
	return out
}

// typeBoolPlan plans an Optional+Computed bool the API keeps only when true (dns
// authoritative and dnssec, graphql allow_mutation): left out, it is false on its own
// check type and null on the others, so it never shows as "known after apply" or as a
// diff after a refresh.
type typeBoolPlan struct{ typ string }

func (p typeBoolPlan) Description(context.Context) string {
	return "false when unset on a " + p.typ + " check, null on other types."
}

func (p typeBoolPlan) MarkdownDescription(ctx context.Context) string { return p.Description(ctx) }

func (p typeBoolPlan) PlanModifyBool(ctx context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	typ, ok := configType(ctx, req.Config, &resp.Diagnostics)
	switch {
	case !ok:
		resp.PlanValue = types.BoolUnknown()
	case typ == p.typ:
		resp.PlanValue = types.BoolValue(false)
	default:
		resp.PlanValue = types.BoolNull()
	}
}

// configType is the configured check type ("http" when left out); ok is false while it
// waits on another resource.
func configType(ctx context.Context, cfg tfsdk.Config, d *diag.Diagnostics) (string, bool) {
	var typ types.String
	d.Append(cfg.GetAttribute(ctx, path.Root("type"), &typ)...)
	if typ.IsUnknown() {
		return "", false
	}
	if typ.IsNull() || typ.ValueString() == "" {
		return "http", true
	}
	return typ.ValueString(), true
}

// sigWarnPlan: sig_warn_days left out is 7 with dnssec on (what the API stores) and null
// without it, so removing it from the configuration goes back to 7 instead of sticking.
type sigWarnPlan struct{}

func (sigWarnPlan) Description(context.Context) string {
	return "7 when unset with dnssec, null without dnssec."
}

func (p sigWarnPlan) MarkdownDescription(ctx context.Context) string { return p.Description(ctx) }

func (sigWarnPlan) PlanModifyInt64(ctx context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	var on types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("dnssec"), &on)...)
	switch {
	case on.IsUnknown():
		resp.PlanValue = types.Int64Unknown()
	case on.ValueBool():
		resp.PlanValue = types.Int64Value(defaultSigWarnDays)
	default:
		resp.PlanValue = types.Int64Null()
	}
}

// resolversFromAPI: the stored list (canonical order) as a set.
func resolversFromAPI(c map[string]any) types.Set {
	raw, _ := c["resolvers"].([]any)
	if len(raw) == 0 {
		return types.SetNull(types.StringType)
	}
	vals := make([]attr.Value, 0, len(raw))
	for _, x := range raw {
		vals = append(vals, types.StringValue(fmt.Sprint(x)))
	}
	return types.SetValueMust(types.StringType, vals)
}

// typeBool reads a bool the API stores only when true: false on its own type, null on
// the others.
func typeBool(c map[string]any, k, typ string) types.Bool {
	if fmt.Sprint(c["type"]) != typ {
		return types.BoolNull()
	}
	return jBool(c, k)
}

// ---- graphql (#305) ------------------------------------------------------------------

const (
	maxQueryBytes     = 8 * 1024
	maxVariablesBytes = 4 * 1024
)

var (
	// steps.TOKEN_RE: a builtin, an org secret or a step variable
	stepToken = regexp.MustCompile(`\{\{\s*(\$timestamp|\$uuid|\$random|secret\.[A-Za-z][A-Za-z0-9_]{0,63}|[A-Za-z][A-Za-z0-9_]{0,31})\s*\}\}`)
	gqlName   = regexp.MustCompile(`^[_A-Za-z][_0-9A-Za-z]{0,127}$`)
	gqlSkip   = regexp.MustCompile(`"""[\s\S]*?"""|"(?:\\.|[^"\\\n])*"|#[^\n]*`)
	gqlTok    = regexp.MustCompile(`[_A-Za-z][_0-9A-Za-z]*|[{}()]`)
)

type gqlOp struct{ kind, name string }

// gqlOperations mirrors graphqlcheck.operations: the executable operations in a document
// (the { ... } shorthand is an unnamed query; comments, strings and fragments are skipped).
func gqlOperations(query string) []gqlOp {
	text := gqlSkip.ReplaceAllString(query, " ")
	var ops []gqlOp
	depth, paren := 0, 0
	var words []string
	for _, t := range gqlTok.FindAllString(text, -1) {
		switch {
		case t == "(":
			paren++
		case t == ")":
			if paren > 0 {
				paren--
			}
		case t == "{":
			if depth == 0 && paren == 0 {
				if len(words) == 0 {
					ops = append(ops, gqlOp{"query", ""})
				} else if contains([]string{"query", "mutation", "subscription"}, words[0]) {
					name := ""
					if len(words) > 1 {
						name = words[1]
					}
					ops = append(ops, gqlOp{words[0], name})
				}
				words = nil
			}
			depth++
		case t == "}":
			if depth > 0 {
				depth--
			}
		case depth == 0 && paren == 0:
			words = append(words, t)
		}
	}
	return ops
}

// gqlOperation is the kind of operation a check runs (query or mutation; also
// subscription, which the API refuses), or a problem.
func gqlOperation(query, opName string) (string, string) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", "a graphql check needs query"
	}
	ops := gqlOperations(q)
	if len(ops) == 0 {
		return "", "query has no operation (query { ... })"
	}
	if len(ops) > 1 && opName == "" {
		return "", "query has several operations: set operation_name to the one to run"
	}
	for _, o := range ops {
		if opName == "" || o.name == opName {
			return o.kind, ""
		}
	}
	return "", fmt.Sprintf("there is no operation named %s in query", opName)
}

func graphqlProblems(m *checkModel) []string {
	var out []string
	if m.URL.IsNull() {
		out = append(out, "a graphql check needs url: the endpoint's https URL, on a verified domain")
	}
	opName, nameKnown := "", true
	switch v := m.OperationName; {
	case v.IsUnknown():
		nameKnown = false
	case !v.IsNull():
		opName = v.ValueString()
		if !gqlName.MatchString(opName) {
			out = append(out, "operation_name is a GraphQL name (letters, digits and _)")
			nameKnown = false
		}
	}
	switch q := m.Query; {
	case q.IsNull():
		out = append(out, "a graphql check needs query")
	case !q.IsUnknown():
		text := strings.TrimSpace(q.ValueString())
		if len(text) > maxQueryBytes {
			out = append(out, "query is at most 8 KB")
		}
		if stepToken.MatchString(text) {
			out = append(out, "query is plain GraphQL: pass values in variables, secrets in headers or auth")
		}
		if nameKnown {
			kind, p := gqlOperation(text, opName)
			switch {
			case p != "":
				out = append(out, p)
			case kind == "subscription":
				out = append(out, "subscriptions are not checked: use a query")
			case kind == "mutation" && !m.AllowMutation.IsUnknown() && !m.AllowMutation.ValueBool():
				out = append(out, "this is a mutation: it would run every few minutes from every location; "+
					"set allow_mutation = true if that is safe (a test record, an idempotent call)")
			}
		}
	}
	if m.Variables.known() {
		if raw, err := parseKind(jsonObject, m.Variables.ValueString()); err == nil {
			text := compactJSON(raw)
			if len(text) > maxVariablesBytes {
				out = append(out, "variables is a JSON object of at most 4 KB")
			}
			if strings.Contains(text, "{{") {
				out = append(out, "variables are plain values: secrets go in headers or auth")
			}
		}
	}
	if m.Assert.known() {
		if raw, err := parseKind(jsonAsserts, m.Assert.ValueString()); err == nil {
			for _, it := range raw.([]any) {
				if src := pyStr(it.(map[string]any)["source"]); src != "" && src != "json" {
					out = append(out, "a graphql assertion checks a JSON path (source json), e.g. $.data.viewer.id")
					break
				}
			}
		}
	}
	if known(m.Headers) {
		for k := range m.Headers.Elements() {
			if strings.EqualFold(strings.TrimSpace(k), "Content-Type") {
				out = append(out, "headers: Content-Type is set for you (application/json)")
			}
		}
	}
	out = append(out, authProblems(m.Auth)...)
	return out
}

// operationPlan works out the read-only operation (query or mutation) from the
// configured query and operation_name, so it is known in the plan.
type operationPlan struct{}

func (operationPlan) Description(context.Context) string {
	return "Works out the operation from query and operation_name."
}

func (p operationPlan) MarkdownDescription(ctx context.Context) string { return p.Description(ctx) }

func (operationPlan) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	typ, ok := configType(ctx, req.Config, &resp.Diagnostics)
	if !ok {
		resp.PlanValue = types.StringUnknown()
		return
	}
	if typ != "graphql" {
		resp.PlanValue = types.StringNull()
		return
	}
	var q, name types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("query"), &q)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("operation_name"), &name)...)
	resp.PlanValue = types.StringUnknown()
	if !known(q) || name.IsUnknown() {
		return
	}
	if kind, p := gqlOperation(q.ValueString(), name.ValueString()); p == "" {
		resp.PlanValue = types.StringValue(kind)
	}
}

// queryFromAPI: the API trims the query; a configured query equal but for surrounding
// whitespace (a heredoc's last newline) keeps its spelling.
func queryFromAPI(c map[string]any, prior types.String) types.String {
	v := jStr(c, "query")
	if known(prior) && strings.TrimSpace(prior.ValueString()) == v.ValueString() {
		return prior
	}
	return v
}
