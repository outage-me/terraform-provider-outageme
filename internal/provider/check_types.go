package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The check types of v0.5.0: webhook (#304, src/monitor/webhookcheck.py), mcp and model
// (#306, src/monitor/mcpcheck.py and modelcheck.py). The checks below mirror their
// validate() so a mistake shows at plan time; the API remains the judge.

// ---- webhook (#304) ------------------------------------------------------------------

// signingModel is a webhook check's signing block. Like auth, it names an org secret and
// never holds a value.
type signingModel struct {
	Scheme          types.String `tfsdk:"scheme"`
	Secret          types.String `tfsdk:"secret"`
	Header          types.String `tfsdk:"header"`
	Algo            types.String `tfsdk:"algo"`
	Encoding        types.String `tfsdk:"encoding"`
	Template        types.String `tfsdk:"template"`
	Prefix          types.String `tfsdk:"prefix"`
	TimestampHeader types.String `tfsdk:"timestamp_header"`
}

func (s *signingModel) fields() map[string]*types.String {
	return map[string]*types.String{
		"scheme": &s.Scheme, "secret": &s.Secret, "header": &s.Header, "algo": &s.Algo,
		"encoding": &s.Encoding, "template": &s.Template, "prefix": &s.Prefix,
		"timestamp_header": &s.TimestampHeader,
	}
}

// signingFields: what each scheme keeps besides scheme (webhookcheck.validate).
var signingFields = map[string][]string{
	"none":     {},
	"standard": {"secret"},
	"stripe":   {"secret", "header"},
	"hmac":     {"secret", "header", "algo", "encoding", "template", "prefix", "timestamp_header"},
}

// signingDefaults: what the API stores when a field is left out.
var signingDefaults = map[string]map[string]string{
	"stripe": {"header": "Stripe-Signature"},
	"hmac":   {"header": "X-Signature", "algo": "sha256", "encoding": "hex", "template": "{body}"},
}

// defaultEvent is what the API stores when a webhook check has no event.
const defaultEvent = `{"type":"outage_me.test"}`

func signingBody(s *signingModel) map[string]any {
	if s == nil {
		return nil
	}
	b := map[string]any{}
	for k, v := range s.fields() {
		putStr(b, k, *v)
	}
	return b
}

// signingFromAPI maps the stored signing back. {"scheme": "none"} is what the API stores
// for no block, so it reads back as no block unless the configuration wrote one.
func signingFromAPI(raw any, prior *signingModel) *signingModel {
	a, _ := raw.(map[string]any)
	scheme := fmt.Sprint(a["scheme"])
	if len(a) == 0 || (scheme == "none" && prior == nil) {
		return nil
	}
	out := &signingModel{}
	var pf map[string]*types.String
	if prior != nil {
		pf = prior.fields()
	}
	blockFromAPI(a, scheme, out.fields(), pf, signingDefaults)
	return out
}

var (
	builtinToken = regexp.MustCompile(`^\{\{\s*(\$timestamp|\$uuid|\$random)\s*\}\}$`)
	anyToken     = regexp.MustCompile(`\{\{.*?\}\}`)
	secretRef    = regexp.MustCompile(`\{\{\s*secret\.[A-Za-z][A-Za-z0-9_]{0,63}\s*\}\}`)
	headerName   = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	secretName   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	toolName     = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,128}$`)
	protoVersion = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	modelID      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$`)
	templateVar  = regexp.MustCompile(`\{([^{}]*)\}`)
)

const (
	maxEventBytes     = 8 * 1024
	maxArgumentsBytes = 4096
	maxExpectedTools  = 50
)

// compactJSON is the JSON text the API measures (Python json.dumps; close enough here,
// the API has the last word on the exact byte count).
func compactJSON(raw any) string {
	b, _ := json.Marshal(raw)
	return string(b)
}

func eventProblems(v jsonValue) []string {
	if !v.known() {
		return nil
	}
	raw, err := parseKind(jsonObject, v.ValueString())
	if err != nil {
		return nil // reported by the attribute's own validation
	}
	text := compactJSON(raw)
	var out []string
	if len(text) > maxEventBytes {
		out = append(out, "event is at most 8 KB of JSON")
	}
	for _, t := range anyToken.FindAllString(text, -1) {
		if !builtinToken.MatchString(t) {
			out = append(out, "event may use {{$timestamp}}, {{$uuid}} and {{$random}} only (secrets only ever sign it)")
			break
		}
	}
	return out
}

func signingProblems(s *signingModel, reject types.Bool) []string {
	var out []string
	scheme := "none"
	if s != nil {
		if s.Scheme.IsUnknown() {
			return nil
		}
		scheme = s.Scheme.ValueString()
		allowed, ok := signingFields[scheme]
		if !ok {
			return []string{"signing.scheme is one of stripe, standard, hmac, none"}
		}
		keep := map[string]bool{"scheme": true}
		for _, f := range allowed {
			keep[f] = true
		}
		var extra []string
		for k, v := range s.fields() {
			if !keep[k] && !v.IsNull() {
				extra = append(extra, k)
			}
		}
		sort.Strings(extra)
		for _, k := range extra {
			out = append(out, fmt.Sprintf("signing.%s is not used by scheme %q", k, scheme))
		}
		if scheme != "none" && s.Secret.IsNull() {
			out = append(out, "signing.secret is required: the name of an outageme_secret")
		} else if known(s.Secret) && !secretName.MatchString(s.Secret.ValueString()) {
			out = append(out, "signing.secret is an outageme_secret name (a letter, then letters, digits or _)")
		}
		if scheme == "hmac" {
			out = append(out, hmacSigningProblems(s)...)
		}
	}
	if reject.ValueBool() && scheme == "none" {
		out = append(out, "reject_bad_signature needs a signing scheme (stripe, standard or hmac)")
	}
	return out
}

func hmacSigningProblems(s *signingModel) []string {
	var out []string
	if v := s.Algo; known(v) && !contains([]string{"sha256", "sha1", "sha512"}, strings.ToLower(v.ValueString())) {
		out = append(out, "signing.algo is sha256, sha1 or sha512")
	}
	if v := s.Encoding; known(v) && v.ValueString() != "hex" && v.ValueString() != "base64" {
		out = append(out, "signing.encoding is hex or base64")
	}
	if v := s.Template; known(v) {
		tpl := v.ValueString()
		ok := len(tpl) <= 256 && strings.Contains(tpl, "{body}")
		for _, m := range templateVar.FindAllStringSubmatch(tpl, -1) {
			ok = ok && contains([]string{"body", "timestamp", "id"}, m[1])
		}
		if !ok {
			out = append(out, "signing.template signs {body}, and may add {timestamp} and {id}")
		} else if strings.Contains(tpl, "{timestamp}") && s.TimestampHeader.IsNull() {
			out = append(out, "a signing.template with {timestamp} needs signing.timestamp_header to send it")
		}
	}
	if v := s.Prefix; known(v) && (len(v.ValueString()) > 32 || strings.ContainsAny(v.ValueString(), "\r\n")) {
		out = append(out, "signing.prefix is at most 32 characters")
	}
	for k, v := range map[string]types.String{"header": s.Header, "timestamp_header": s.TimestampHeader} {
		if known(v) && !headerName.MatchString(strings.TrimSpace(v.ValueString())) {
			out = append(out, fmt.Sprintf("signing.%s is a header name (letters, digits and -)", k))
		}
	}
	sort.Strings(out)
	return out
}

// webhookHeaderProblems: plain values only (the signature is added), and the test
// marker header is the API's.
func webhookHeaderProblems(h types.Map) []string {
	if h.IsNull() || h.IsUnknown() {
		return nil
	}
	var out []string
	keys := make([]string, 0, len(h.Elements()))
	for k := range h.Elements() {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.EqualFold(strings.TrimSpace(k), "X-OutageMe-Test") {
			out = append(out, "headers: X-OutageMe-Test is added for you")
		}
		if s, ok := h.Elements()[k].(types.String); ok && known(s) && strings.Contains(s.ValueString(), "{{") {
			out = append(out, fmt.Sprintf("headers: %s is a plain value on a webhook check (the signature is added for you)", k))
		}
	}
	return out
}

// ---- mcp (#306) ----------------------------------------------------------------------

// toolCallModel is an MCP check's tool_call block (verified domains only; called only
// when the server annotates the tool readOnlyHint).
type toolCallModel struct {
	Name      types.String `tfsdk:"name"`
	Arguments jsonValue    `tfsdk:"arguments"`
	Assert    jsonValue    `tfsdk:"assert"`
}

func toolCallBody(t *toolCallModel, d *diagHolder) map[string]any {
	if t == nil {
		return nil
	}
	b := map[string]any{}
	putStr(b, "name", t.Name)
	for k, v := range map[string]jsonValue{"arguments": t.Arguments, "assert": t.Assert} {
		if !v.known() {
			continue
		}
		raw, err := parseKind(v.kind, v.ValueString())
		if err != nil {
			d.d.AddAttributeError(path.Root("tool_call").AtName(k), "Invalid tool_call."+k, err.Error())
			continue
		}
		b[k] = raw
	}
	return b
}

func toolCallFromAPI(raw any, prior *toolCallModel) *toolCallModel {
	a, _ := raw.(map[string]any)
	if len(a) == 0 {
		return nil
	}
	pa, pas := jsonNull(jsonObject), jsonNull(jsonAsserts)
	out := &toolCallModel{Name: jStr(a, "name")}
	if prior != nil {
		pa, pas = prior.Arguments, prior.Assert
		if known(prior.Name) && strings.TrimSpace(prior.Name.ValueString()) == out.Name.ValueString() {
			out.Name = prior.Name
		}
	}
	out.Arguments = jsonFromAPI(jsonObject, a["arguments"], pa)
	out.Assert = jsonFromAPI(jsonAsserts, a["assert"], pas)
	return out
}

func toolCallProblems(t *toolCallModel) []string {
	if t == nil {
		return nil
	}
	var out []string
	if t.Name.IsNull() || (known(t.Name) && !toolName.MatchString(strings.TrimSpace(t.Name.ValueString()))) {
		out = append(out, "tool_call.name is the tool to call (letters, digits and _ . / -, up to 128)")
	}
	if t.Arguments.known() {
		if raw, err := parseKind(jsonObject, t.Arguments.ValueString()); err == nil {
			text := compactJSON(raw)
			if len(text) > maxArgumentsBytes {
				out = append(out, "tool_call.arguments is a JSON object of at most 4 KB")
			}
			if secretRef.MatchString(text) {
				out = append(out, "tool_call.arguments can't name a secret")
			}
		}
	}
	return out
}

func mcpProblems(m *checkModel) []string {
	var out []string
	if known(m.ExpectTools) {
		var tools []types.String
		m.ExpectTools.ElementsAs(context.Background(), &tools, false)
		if len(tools) > maxExpectedTools {
			out = append(out, fmt.Sprintf("expect_tools is a list of up to %d tool names", maxExpectedTools))
		}
		for _, t := range tools {
			if known(t) && !toolName.MatchString(t.ValueString()) {
				out = append(out, fmt.Sprintf("expect_tools: %q is not a tool name (letters, digits and _ . / -)", t.ValueString()))
			}
		}
	}
	if v := m.ExpectProtocol; known(v) && !protoVersion.MatchString(strings.TrimSpace(v.ValueString())) {
		out = append(out, "expect_protocol is an MCP protocol version like 2025-06-18")
	}
	out = append(out, toolCallProblems(m.ToolCall)...)
	out = append(out, authProblems(m.Auth)...)
	return out
}

// ---- model (#306) --------------------------------------------------------------------

var modelProviders = []string{"openai", "anthropic", "gemini", "openai_compatible"}

func modelProblems(m *checkModel) []string {
	var out []string
	p := m.ModelProvider
	switch {
	case p.IsNull():
		out = append(out, "a model check needs model_provider: "+strings.Join(modelProviders, ", "))
	case known(p) && !contains(modelProviders, p.ValueString()):
		out = append(out, "model_provider is one of "+strings.Join(modelProviders, ", "))
	}
	if m.Model.IsNull() {
		out = append(out, "a model check needs model, the model id (e.g. gpt-4o-mini)")
	} else if known(m.Model) && !modelID.MatchString(m.Model.ValueString()) {
		out = append(out, "model is the model id, e.g. gpt-4o-mini or claude-haiku-4-5")
	}
	if m.Secret.IsNull() {
		out = append(out, "a model check needs secret: the outageme_secret holding the API key")
	} else if known(m.Secret) && !secretName.MatchString(m.Secret.ValueString()) {
		out = append(out, "secret is an outageme_secret name (a letter, then letters, digits or _)")
	}
	if known(p) {
		compat := p.ValueString() == "openai_compatible"
		if compat && m.URL.IsNull() {
			out = append(out, "model_provider openai_compatible needs url (https, on a verified domain)")
		}
		if !compat && !m.URL.IsNull() {
			out = append(out, "url is only for model_provider openai_compatible")
		}
		if compat && known(m.URL) && !strings.HasPrefix(strings.TrimSpace(m.URL.ValueString()), "https://") {
			out = append(out, "an OpenAI-compatible endpoint is an https:// URL")
		}
	}
	if v := m.Interval; known(v) && v.ValueInt64() != 5 && v.ValueInt64() != 15 {
		out = append(out, "a model check runs every 5 or 15 minutes (each call costs you tokens)")
	}
	return out
}

// callsPerMonth mirrors modelcheck.calls_per_month.
func callsPerMonth(interval int64, locations int) int64 {
	if interval <= 0 {
		interval = 15
	}
	if locations < 1 {
		locations = 1
	}
	return (60 / interval) * 24 * 30 * int64(locations)
}

// callsPerMonthPlan works out calls_per_month in the plan when it can, so a changed
// interval shows the new number instead of "known after apply", and an unchanged model
// check never shows it at all.
type callsPerMonthPlan struct{}

func (callsPerMonthPlan) Description(context.Context) string {
	return "Computes calls per month from type, interval and locations."
}

func (p callsPerMonthPlan) MarkdownDescription(ctx context.Context) string { return p.Description(ctx) }

func (callsPerMonthPlan) PlanModifyInt64(ctx context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if req.Plan.Raw.IsNull() || !req.PlanValue.IsUnknown() {
		return
	}
	var typ types.String
	var interval types.Int64
	var locs types.List
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("type"), &typ)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("interval"), &interval)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("locations"), &locs)...)
	if typ.IsUnknown() {
		return
	}
	if typ.ValueString() != "model" {
		resp.PlanValue = types.Int64Null()
		return
	}
	if interval.IsUnknown() || locs.IsUnknown() {
		return
	}
	n := len(locs.Elements())
	if locs.IsNull() {
		n = 3 // the API's default locations
	}
	resp.PlanValue = types.Int64Value(callsPerMonth(interval.ValueInt64(), n))
}

// known: set in the configuration and not waiting on another resource.
func known(v interface {
	IsNull() bool
	IsUnknown() bool
}) bool {
	return !v.IsNull() && !v.IsUnknown()
}
