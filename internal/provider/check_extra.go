package provider

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ---- auth (#303) ---------------------------------------------------------------------

// authModel is an http check's auth block. It names org secrets (outageme_secret); it
// never holds a value.
type authModel struct {
	Kind            types.String `tfsdk:"kind"`
	Secret          types.String `tfsdk:"secret"`
	Header          types.String `tfsdk:"header"`
	Username        types.String `tfsdk:"username"`
	TokenURL        types.String `tfsdk:"token_url"`
	ClientID        types.String `tfsdk:"client_id"`
	Scope           types.String `tfsdk:"scope"`
	Audience        types.String `tfsdk:"audience"`
	ClientAuth      types.String `tfsdk:"client_auth"`
	Algo            types.String `tfsdk:"algo"`
	Encoding        types.String `tfsdk:"encoding"`
	Template        types.String `tfsdk:"template"`
	Prefix          types.String `tfsdk:"prefix"`
	TimestampHeader types.String `tfsdk:"timestamp_header"`
}

func (a *authModel) fields() map[string]*types.String {
	return map[string]*types.String{
		"kind": &a.Kind, "secret": &a.Secret, "header": &a.Header, "username": &a.Username,
		"token_url": &a.TokenURL, "client_id": &a.ClientID, "scope": &a.Scope, "audience": &a.Audience,
		"client_auth": &a.ClientAuth, "algo": &a.Algo, "encoding": &a.Encoding, "template": &a.Template,
		"prefix": &a.Prefix, "timestamp_header": &a.TimestampHeader,
	}
}

func authBody(a *authModel) map[string]any {
	if a == nil {
		return nil
	}
	b := map[string]any{}
	for k, v := range a.fields() {
		putStr(b, k, *v)
	}
	return b
}

// authFromAPI maps the stored auth back. A field the API filled with its default stays
// null when the configuration (prior) left it out, and a value the API only re-cased or
// trimmed keeps the configured spelling, so neither shows as a diff.
func authFromAPI(raw any, prior *authModel) *authModel {
	a, _ := raw.(map[string]any)
	if len(a) == 0 {
		return nil
	}
	out := &authModel{}
	kind := fmt.Sprint(a["kind"])
	pf := map[string]*types.String{}
	if prior != nil {
		pf = prior.fields()
	}
	for k, dst := range out.fields() {
		*dst = jStr(a, k)
		p, ok := pf[k]
		if !ok || p.IsUnknown() {
			continue
		}
		if p.IsNull() {
			if d, has := authDefaults[kind][k]; has && dst.ValueString() == d {
				*dst = types.StringNull()
			}
			continue
		}
		same := strings.TrimSpace(p.ValueString()) == dst.ValueString()
		if k == "algo" {
			same = strings.EqualFold(p.ValueString(), dst.ValueString())
		}
		if same {
			*dst = *p
		}
	}
	if prior == nil { // import: drop the defaults so a minimal config matches
		for k, d := range authDefaults[kind] {
			if f := out.fields()[k]; f.ValueString() == d {
				*f = types.StringNull()
			}
		}
	}
	return out
}

// authProblems lists what the API would refuse or silently drop (a dropped field would
// read back as null and never converge).
func authProblems(a *authModel) []string {
	if a == nil {
		return nil
	}
	var out []string
	if a.Kind.IsUnknown() {
		return nil
	}
	kind := a.Kind.ValueString()
	allowed, ok := authFields[kind]
	if !ok {
		return []string{"auth.kind is one of bearer, header, basic, oauth2, hmac"}
	}
	if a.Secret.IsNull() {
		out = append(out, "auth.secret is required: the name of an outageme_secret")
	}
	keep := map[string]bool{"kind": true, "secret": true}
	for _, f := range allowed {
		keep[f] = true
	}
	var extra []string
	for k, v := range a.fields() {
		if !keep[k] && !v.IsNull() {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		out = append(out, fmt.Sprintf("auth.%s is not used by kind %q", k, kind))
	}
	need := map[string][]string{"header": {"header"}, "basic": {"username"}, "oauth2": {"token_url", "client_id"}}
	for _, k := range need[kind] {
		if a.fields()[k].IsNull() {
			out = append(out, fmt.Sprintf("auth.%s is required for kind %q", k, kind))
		}
	}
	return out
}

// ---- type-specific attributes --------------------------------------------------------

// onlyFor: attributes that only one or a few check types take. The API ignores them on
// other types, so they would read back as null and show a diff forever. http, tcp and dns
// keep their 0.3 leniency for their own attributes; the newer types are strict.
var onlyFor = map[string][]string{
	"period": {"heartbeat"}, "cron": {"heartbeat"}, "tz": {"heartbeat"}, "grace": {"heartbeat"},
	"max_run": {"heartbeat"}, "rotation": {"heartbeat"},
	"steps": {"api"}, "max_total_ms": {"api"},
	"auth": {"http"},
}

// probedOnly: attributes a heartbeat or api check never takes.
var probedOnly = map[string][]string{
	"heartbeat": {"url", "method", "headers", "body", "expect", "keyword", "keyword_absent", "max_ms",
		"follow", "host", "port", "banner", "record", "answer", "interval", "timeout", "locations"},
	"api": {"url", "method", "headers", "body", "expect", "keyword", "keyword_absent", "max_ms",
		"follow", "host", "port", "banner", "record", "answer"},
}

func (m *checkModel) setInConfig() map[string]bool {
	set := map[string]bool{}
	for k, v := range map[string]interface{ IsNull() bool }{
		"url": m.URL, "method": m.Method, "headers": m.Headers, "body": m.Body, "expect": m.Expect,
		"keyword": m.Keyword, "keyword_absent": m.KeywordAbsent, "max_ms": m.MaxMs, "follow": m.Follow,
		"host": m.Host, "port": m.Port, "banner": m.Banner, "record": m.Record, "answer": m.Answer,
		"interval": m.Interval, "timeout": m.Timeout, "locations": m.Locations,
		"period": m.Period, "cron": m.Cron, "tz": m.TZ, "grace": m.Grace, "max_run": m.MaxRun,
		"rotation": m.Rotation, "steps": m.Steps, "max_total_ms": m.MaxTotalMs,
	} {
		set[k] = !v.IsNull()
	}
	set["auth"] = m.Auth != nil
	return set
}

// configProblems validates the type-specific shape of a configuration (unknown type: skip).
func configProblems(m *checkModel) []string {
	if m.Type.IsUnknown() {
		return nil
	}
	typ := m.Type.ValueString()
	if typ == "" {
		typ = "http"
	}
	set := m.setInConfig()
	var out []string
	var names []string
	for k := range onlyFor {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if set[k] && !contains(onlyFor[k], typ) {
			out = append(out, fmt.Sprintf("%s is for %s checks, not %s", k, strings.Join(onlyFor[k], "/"), typ))
		}
	}
	for _, k := range probedOnly[typ] {
		if set[k] {
			out = append(out, fmt.Sprintf("%s is not used by %s checks", k, typ))
		}
	}
	switch typ {
	case "heartbeat":
		if set["period"] == set["cron"] && !m.Period.IsUnknown() && !m.Cron.IsUnknown() {
			out = append(out, "a heartbeat takes period (seconds) or cron, exactly one of them")
		}
		if set["tz"] && !set["cron"] {
			out = append(out, "tz only applies to cron")
		}
	case "api":
		if !set["steps"] {
			out = append(out, "an api check needs steps")
		}
	case "http":
		out = append(out, authProblems(m.Auth)...)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ---- heartbeat (#296) ----------------------------------------------------------------

var cronMacros = map[string]string{"@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *", "@monthly": "0 0 1 * *",
	"@weekly": "0 0 * * 0", "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@hourly": "0 * * * *"}

// normCron is the API's spelling of a cron expression (heartbeat.Cron.expr).
func normCron(s string) string {
	t := strings.TrimSpace(s)
	if m, ok := cronMacros[strings.ToLower(t)]; ok {
		return m
	}
	return strings.Join(strings.Fields(t), " ")
}

// rotates: a new non-empty rotation value asks for a new ping URL. Removing it doesn't.
func rotates(old, nw types.String) bool {
	return !nw.IsNull() && !nw.Equal(old)
}

// pingURLPlan keeps the stored ping URL in the plan unless `rotation` changes.
type pingURLPlan struct{}

func (pingURLPlan) Description(context.Context) string {
	return "Keeps the ping URL unless rotation changes."
}

func (p pingURLPlan) MarkdownDescription(ctx context.Context) string { return p.Description(ctx) }

func (pingURLPlan) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || !req.PlanValue.IsUnknown() {
		return
	}
	var old, nw types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("rotation"), &old)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("rotation"), &nw)...)
	if rotates(old, nw) {
		return
	}
	resp.PlanValue = req.StateValue
}

// createCheck POSTs a check and returns it with its ping URL (heartbeats). An API that
// answers without the URL (before the rule-field fix) gets a rotate: nobody has seen the
// first URL, so nothing is lost.
func createCheck(ctx context.Context, c *Client, body map[string]any) (map[string]any, string, error) {
	var out struct {
		Check   map[string]any `json:"check"`
		PingURL string         `json:"ping_url"`
	}
	if err := c.do(ctx, "POST", "/v1/monitor/checks", body, &out); err != nil {
		return nil, "", err
	}
	if out.PingURL != "" || fmt.Sprint(out.Check["type"]) != "heartbeat" {
		return out.Check, out.PingURL, nil
	}
	chk, u, err := rotateCheck(ctx, c, fmt.Sprint(out.Check["check_id"]))
	if err != nil {
		return out.Check, "", fmt.Errorf("the heartbeat was created but its ping URL was not returned, and rotating it failed: %w", err)
	}
	return chk, u, nil
}

// rotateCheck asks for a new heartbeat URL; the old one stops at once.
func rotateCheck(ctx context.Context, c *Client, id string) (map[string]any, string, error) {
	var out struct {
		Check   map[string]any `json:"check"`
		PingURL string         `json:"ping_url"`
	}
	if err := c.do(ctx, "POST", "/v1/monitor/checks/"+url.PathEscape(id)+"/rotate", nil, &out); err != nil {
		return nil, "", err
	}
	if out.PingURL == "" {
		return nil, "", fmt.Errorf("the API returned no ping_url")
	}
	return out.Check, out.PingURL, nil
}
