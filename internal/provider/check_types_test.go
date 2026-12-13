package provider

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// The stored specs below are the real output of src/monitor/model.validate for the
// matching request bodies (verified = {"acme.com"}), so the round-trips test against
// what the API actually stores and returns.

const storedWebhookMin = `{"type": "webhook", "url": "https://hooks.acme.com/stripe", "scheme": "https", "host": "hooks.acme.com", "port": 443, "interval": 15, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "event": {"type": "outage_me.test"}, "signing": {"scheme": "none"}, "reject_bad_signature": false, "headers": {}, "expect": [], "keyword": "", "max_ms": 0, "cert_warn_days": 30, "verified": true, "name": "Webhook hooks.acme.com/stripe"}`

const storedWebhookFull = `{"type": "webhook", "url": "https://hooks.acme.com/gh", "scheme": "https", "host": "hooks.acme.com", "port": 443, "interval": 15, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "event": {"zeta": 1, "action": "opened", "id": "{{$uuid}}"}, "signing": {"scheme": "hmac", "secret": "GH_SECRET", "header": "X-Signature", "algo": "sha256", "encoding": "hex", "template": "{body}", "prefix": "sha256=", "timestamp_header": ""}, "reject_bad_signature": true, "headers": {"X-GitHub-Event": "ping"}, "expect": [], "keyword": "", "max_ms": 0, "cert_warn_days": 30, "verified": true, "secret_refs": ["GH_SECRET"], "name": "Webhook hooks.acme.com/gh"}`

const storedWebhookStripe = `{"type": "webhook", "url": "https://hooks.acme.com/stripe", "scheme": "https", "host": "hooks.acme.com", "port": 443, "interval": 15, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "event": {"type": "outage_me.test"}, "signing": {"scheme": "stripe", "secret": "WHSEC", "header": "Stripe-Signature"}, "reject_bad_signature": false, "headers": {}, "expect": [], "keyword": "", "max_ms": 0, "cert_warn_days": 30, "verified": true, "secret_refs": ["WHSEC"], "name": "Webhook hooks.acme.com/stripe"}`

const storedMcpMin = `{"type": "mcp", "url": "https://mcp.thirdparty.dev/mcp", "scheme": "https", "host": "mcp.thirdparty.dev", "port": 443, "interval": 15, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "expect_tools": [], "expect_protocol": "", "headers": {}, "oauth_metadata": false, "max_ms": 0, "cert_warn_days": 30, "verified": false, "name": "MCP mcp.thirdparty.dev/mcp"}`

const storedMcpFull = `{"type": "mcp", "url": "https://mcp.acme.com/mcp", "scheme": "https", "host": "mcp.acme.com", "port": 443, "interval": 5, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "expect_tools": ["search", "fetch"], "expect_protocol": "2025-06-18", "headers": {}, "oauth_metadata": true, "max_ms": 0, "cert_warn_days": 30, "verified": true, "auth": {"kind": "bearer", "secret": "MCP_TOKEN"}, "tool_call": {"name": "search", "arguments": {"query": "status", "limit": 1}, "assert": [{"source": "json", "op": "exists", "path": "$.content"}, {"source": "json", "op": "eq", "path": "$.isError", "value": false}]}, "secret_refs": ["MCP_TOKEN"], "name": "MCP mcp.acme.com/mcp"}`

const storedMcpEmptyArgs = `{"type": "mcp", "url": "https://mcp.acme.com/mcp", "scheme": "https", "host": "mcp.acme.com", "port": 443, "interval": 5, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "expect_tools": [], "expect_protocol": "", "headers": {}, "oauth_metadata": false, "max_ms": 0, "cert_warn_days": 30, "verified": true, "tool_call": {"name": "ping", "arguments": {}, "assert": []}, "name": "MCP mcp.acme.com/mcp"}`

const storedModelMin = `{"type": "model", "provider": "anthropic", "model": "claude-haiku-4-5", "interval": 15, "secret": "ANTHROPIC_KEY", "stream": true, "host": "api.anthropic.com", "port": 443, "timeout": 20, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "max_ms": 0, "max_ttft_ms": 0, "cert_warn_days": 0, "verified": true, "secret_refs": ["ANTHROPIC_KEY"], "name": "anthropic claude-haiku-4-5", "calls_per_month": 8640}`

const storedModelCompat = `{"type": "model", "provider": "openai_compatible", "model": "llama-3.1-8b", "interval": 5, "secret": "LLM_KEY", "stream": false, "url": "https://llm.acme.com/v1/chat/completions", "host": "llm.acme.com", "port": 443, "timeout": 20, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "max_ms": 0, "max_ttft_ms": 800, "cert_warn_days": 0, "verified": true, "secret_refs": ["LLM_KEY"], "name": "openai_compatible llama-3.1-8b", "calls_per_month": 25920}`

func stored(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	m["check_id"] = "abcdef012345"
	return m
}

func nullSigning() *signingModel {
	s := &signingModel{}
	for _, f := range s.fields() {
		*f = types.StringNull()
	}
	return s
}

func newCheck() checkModel {
	m := emptyCheck()
	m.Event = jsonNull(jsonObject)
	m.RejectBadSignature, m.OAuthMetadata, m.Stream = types.BoolNull(), types.BoolNull(), types.BoolNull()
	m.ExpectTools, m.ExpectProtocol = types.ListNull(types.StringType), types.StringNull()
	m.ModelProvider, m.Model, m.Secret = types.StringNull(), types.StringNull(), types.StringNull()
	m.MaxTTFTMs, m.CallsPerMonth = types.Int64Null(), types.Int64Unknown()
	m.Name = types.StringUnknown()
	m.Resolvers, m.SigWarnDays = types.SetNull(types.StringType), types.Int64Null()
	m.Authoritative, m.DNSSEC, m.AllowMutation = types.BoolNull(), types.BoolNull(), types.BoolNull()
	m.Query, m.OperationName, m.Operation = types.StringNull(), types.StringNull(), types.StringUnknown()
	m.Variables, m.Assert = jsonNull(jsonObject), jsonNull(jsonAsserts)
	m.TLS, m.Service, m.CertWarnDays = types.BoolNull(), types.StringNull(), types.Int64Null()
	m.Mode, m.Viewport, m.Waterfall = types.StringNull(), types.StringNull(), types.Int64Null()
	m.AllowHosts, m.MaxCLS = types.SetNull(types.StringType), types.Float64Null()
	m.MaxLCPMs, m.MaxLoadMs, m.MaxTTFBMs = types.Int64Null(), types.Int64Null(), types.Int64Null()
	m.MaxBytes, m.MaxRequests, m.TrendPct = types.Int64Null(), types.Int64Null(), types.Int64Null()
	m.Hosts, m.SecretRefs = types.ListUnknown(types.StringType), types.ListUnknown(types.StringType)
	return m
}

func mustBody(t *testing.T, m *checkModel) map[string]any {
	t.Helper()
	var d diag.Diagnostics
	b := (&checkResource{}).body(context.Background(), m, &diagHolder{&d})
	if d.HasError() {
		t.Fatal(d)
	}
	// the API sees JSON
	raw, _ := json.Marshal(b)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

// converges: the configuration (cfg, as the plan holds it) and the state after fill agree
// on every attribute the user set, i.e. the next plan is empty.
func converges(t *testing.T, cfg, st checkModel) {
	t.Helper()
	ctx := context.Background()
	semantic := func(a, b jsonValue) bool {
		if a.IsNull() || b.IsNull() {
			return a.IsNull() == b.IsNull()
		}
		eq, _ := a.StringSemanticEquals(ctx, b)
		return eq
	}
	if !semantic(cfg.Event, st.Event) {
		t.Errorf("event: config %s, state %s", cfg.Event, st.Event)
	}
	if (cfg.Signing == nil) != (st.Signing == nil) || (cfg.Signing != nil && *cfg.Signing != *st.Signing) {
		t.Errorf("signing: config %+v, state %+v", cfg.Signing, st.Signing)
	}
	if (cfg.ToolCall == nil) != (st.ToolCall == nil) {
		t.Errorf("tool_call: config %+v, state %+v", cfg.ToolCall, st.ToolCall)
	} else if cfg.ToolCall != nil {
		if !cfg.ToolCall.Name.Equal(st.ToolCall.Name) || !semantic(cfg.ToolCall.Arguments, st.ToolCall.Arguments) ||
			!semantic(cfg.ToolCall.Assert, st.ToolCall.Assert) {
			t.Errorf("tool_call: config %+v, state %+v", cfg.ToolCall, st.ToolCall)
		}
	}
	if (cfg.Auth == nil) != (st.Auth == nil) || (cfg.Auth != nil && *cfg.Auth != *st.Auth) {
		t.Errorf("auth: config %+v, state %+v", cfg.Auth, st.Auth)
	}
	for name, pair := range map[string][2]attr.Value{
		"url": {cfg.URL, st.URL}, "headers": {cfg.Headers, st.Headers}, "expect": {cfg.Expect, st.Expect},
		"keyword": {cfg.Keyword, st.Keyword}, "expect_tools": {cfg.ExpectTools, st.ExpectTools},
		"expect_protocol": {cfg.ExpectProtocol, st.ExpectProtocol}, "model_provider": {cfg.ModelProvider, st.ModelProvider},
		"model": {cfg.Model, st.Model}, "secret": {cfg.Secret, st.Secret},
		"steps": {cfg.Steps, st.Steps}, "period": {cfg.Period, st.Period}, "cron": {cfg.Cron, st.Cron},
	} {
		if !pair[0].Equal(pair[1]) {
			t.Errorf("%s: config %s, state %s", name, pair[0], pair[1])
		}
	}
	// Optional+Computed: only a configured value must come back
	for name, pair := range map[string][2]attr.Value{
		"interval": {cfg.Interval, st.Interval}, "max_ms": {cfg.MaxMs, st.MaxMs},
		"reject_bad_signature": {cfg.RejectBadSignature, st.RejectBadSignature},
		"oauth_metadata":       {cfg.OAuthMetadata, st.OAuthMetadata}, "stream": {cfg.Stream, st.Stream},
		"max_ttft_ms": {cfg.MaxTTFTMs, st.MaxTTFTMs},
	} {
		if !pair[0].IsNull() && !pair[0].IsUnknown() && !pair[0].Equal(pair[1]) {
			t.Errorf("%s: config %s, state %s", name, pair[0], pair[1])
		}
	}
}

func TestWebhookMinimal(t *testing.T) {
	m := newCheck()
	m.Type, m.URL = types.StringValue("webhook"), types.StringValue("https://hooks.acme.com/stripe")
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b := mustBody(t, &m)
	for _, k := range []string{"event", "signing", "tool_call", "provider", "secret", "stream", "reject_bad_signature"} {
		if _, ok := b[k]; ok {
			t.Fatalf("%s must not be sent: %v", k, b)
		}
	}
	cfg := m
	(&checkResource{}).fill(&m, stored(t, storedWebhookMin))
	converges(t, cfg, m)
	if !m.Event.IsNull() || m.Signing != nil || m.RejectBadSignature.ValueBool() || m.Interval.ValueInt64() != 15 ||
		m.Host.ValueString() != "hooks.acme.com" || !m.Stream.IsNull() || !m.CallsPerMonth.IsNull() || m.ToolCall != nil {
		t.Fatalf("defaults must read back as unset: %+v", m)
	}
	// import (no prior): the same
	imp := checkModel{}
	(&checkResource{}).fill(&imp, stored(t, storedWebhookMin))
	if !imp.Event.IsNull() || imp.Signing != nil {
		t.Fatalf("import: %+v %+v", imp.Event, imp.Signing)
	}
	// an event changed in the app shows as a diff
	chg := stored(t, storedWebhookMin)
	chg["event"] = map[string]any{"type": "invoice.paid"}
	(&checkResource{}).fill(&m, chg)
	if m.Event.ValueString() != `{"type":"invoice.paid"}` {
		t.Fatalf("want the drift, got %s", m.Event)
	}
}

func TestWebhookFullRoundTrip(t *testing.T) {
	m := newCheck()
	m.Type, m.URL = types.StringValue("webhook"), types.StringValue("https://hooks.acme.com/gh")
	m.Event = jsonOf(jsonObject, "{\n  \"zeta\": 1, \"action\": \"opened\",\n  \"id\": \"{{$uuid}}\"\n}")
	s := nullSigning()
	s.Scheme, s.Secret, s.Algo, s.Prefix = types.StringValue("hmac"), types.StringValue("GH_SECRET"),
		types.StringValue("SHA256"), types.StringValue("sha256=")
	m.Signing = s
	m.RejectBadSignature = types.BoolValue(true)
	m.Headers = types.MapValueMust(types.StringType, map[string]attr.Value{"X-GitHub-Event": types.StringValue("ping")})
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b := mustBody(t, &m)
	ev, _ := b["event"].(map[string]any)
	sg, _ := b["signing"].(map[string]any)
	if ev["id"] != "{{$uuid}}" || sg["scheme"] != "hmac" || sg["secret"] != "GH_SECRET" || sg["prefix"] != "sha256=" ||
		len(sg) != 4 || b["reject_bad_signature"] != true {
		t.Fatalf("body %v", b)
	}
	cfg := m
	(&checkResource{}).fill(&m, stored(t, storedWebhookFull))
	converges(t, cfg, m)
	if m.Event.ValueString() != cfg.Event.ValueString() {
		t.Fatal("an equal event keeps the configured spelling")
	}
	// import drops the scheme defaults
	imp := checkModel{}
	(&checkResource{}).fill(&imp, stored(t, storedWebhookFull))
	if imp.Signing == nil || !imp.Signing.Header.IsNull() || !imp.Signing.Template.IsNull() ||
		imp.Signing.Prefix.ValueString() != "sha256=" || imp.Event.ValueString() != `{"action":"opened","id":"{{$uuid}}","zeta":1}` {
		t.Fatalf("import: %+v %s", imp.Signing, imp.Event)
	}
	// stripe: the default header doesn't show
	m = newCheck()
	m.Type, m.URL = types.StringValue("webhook"), types.StringValue("https://hooks.acme.com/stripe")
	s = nullSigning()
	s.Scheme, s.Secret = types.StringValue("stripe"), types.StringValue("WHSEC")
	m.Signing = s
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedWebhookStripe))
	converges(t, cfg, m)
	// an explicit scheme "none" block stays a block
	m = newCheck()
	m.Type, m.URL = types.StringValue("webhook"), types.StringValue("https://hooks.acme.com/stripe")
	s = nullSigning()
	s.Scheme = types.StringValue("none")
	m.Signing = s
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedWebhookMin))
	converges(t, cfg, m)
}

func TestMcpRoundTrip(t *testing.T) {
	// a third-party server: handshake only
	m := newCheck()
	m.Type, m.URL = types.StringValue("mcp"), types.StringValue("https://mcp.thirdparty.dev/mcp")
	cfg := m
	(&checkResource{}).fill(&m, stored(t, storedMcpMin))
	converges(t, cfg, m)
	if m.Verified.ValueBool() || m.Interval.ValueInt64() != 15 || m.OAuthMetadata.ValueBool() || !m.ExpectTools.IsNull() {
		t.Fatalf("%+v", m)
	}

	m = newCheck()
	m.Type, m.URL = types.StringValue("mcp"), types.StringValue("https://mcp.acme.com/mcp")
	m.ExpectTools = types.ListValueMust(types.StringType, []attr.Value{types.StringValue("search"), types.StringValue("fetch")})
	m.ExpectProtocol, m.OAuthMetadata = types.StringValue("2025-06-18"), types.BoolValue(true)
	a := nullAuth()
	a.Kind, a.Secret = types.StringValue("bearer"), types.StringValue("MCP_TOKEN")
	m.Auth = a
	m.ToolCall = &toolCallModel{Name: types.StringValue("search"),
		Arguments: jsonOf(jsonObject, `{"limit":1,"query":"status"}`),
		Assert:    jsonOf(jsonAsserts, `[{"op":"exists","path":"$.content","value":1},{"op":"eq","path":"$.isError","value":false}]`)}
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b := mustBody(t, &m)
	tc, _ := b["tool_call"].(map[string]any)
	args, _ := tc["arguments"].(map[string]any)
	as, _ := tc["assert"].([]any)
	if tc["name"] != "search" || args["query"] != "status" || len(as) != 2 || b["oauth_metadata"] != true ||
		len(b["expect_tools"].([]any)) != 2 || b["auth"] == nil {
		t.Fatalf("body %v", b)
	}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedMcpFull))
	converges(t, cfg, m)
	if m.ToolCall.Assert.ValueString() != cfg.ToolCall.Assert.ValueString() {
		t.Fatal("an equal assert list keeps the configured spelling")
	}
	// import
	imp := checkModel{}
	(&checkResource{}).fill(&imp, stored(t, storedMcpFull))
	if imp.ToolCall == nil || imp.ToolCall.Arguments.ValueString() != `{"limit":1,"query":"status"}` ||
		!strings.Contains(imp.ToolCall.Assert.ValueString(), `"source":"json"`) {
		t.Fatalf("import: %+v", imp.ToolCall)
	}
	// a tool call without arguments or asserts: the API's {} and [] read back as unset
	m = newCheck()
	m.Type, m.URL = types.StringValue("mcp"), types.StringValue("https://mcp.acme.com/mcp")
	m.ToolCall = &toolCallModel{Name: types.StringValue("ping"), Arguments: jsonNull(jsonObject), Assert: jsonNull(jsonAsserts)}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedMcpEmptyArgs))
	converges(t, cfg, m)
	// ... and an explicit jsonencode({}) / jsonencode([]) stays as written
	m.ToolCall = &toolCallModel{Name: types.StringValue("ping"), Arguments: jsonOf(jsonObject, "{}"), Assert: jsonOf(jsonAsserts, "[]")}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedMcpEmptyArgs))
	converges(t, cfg, m)
	if m.ToolCall.Arguments.ValueString() != "{}" || m.ToolCall.Assert.ValueString() != "[]" {
		t.Fatalf("%+v", m.ToolCall)
	}
}

func TestModelRoundTrip(t *testing.T) {
	m := newCheck()
	m.Type, m.ModelProvider = types.StringValue("model"), types.StringValue("anthropic")
	m.Model, m.Secret = types.StringValue("claude-haiku-4-5"), types.StringValue("ANTHROPIC_KEY")
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b := mustBody(t, &m)
	if b["provider"] != "anthropic" || b["model"] != "claude-haiku-4-5" || b["secret"] != "ANTHROPIC_KEY" {
		t.Fatalf("body %v", b)
	}
	for _, k := range []string{"model_provider", "stream", "url", "calls_per_month", "event"} {
		if _, ok := b[k]; ok {
			t.Fatalf("%s must not be sent: %v", k, b)
		}
	}
	cfg := m
	(&checkResource{}).fill(&m, stored(t, storedModelMin))
	converges(t, cfg, m)
	if !m.Stream.ValueBool() || m.CallsPerMonth.ValueInt64() != 8640 || m.Interval.ValueInt64() != 15 ||
		m.Host.ValueString() != "api.anthropic.com" || !m.URL.IsNull() || m.Timeout.ValueInt64() != 20 ||
		m.Name.ValueString() != "anthropic claude-haiku-4-5" {
		t.Fatalf("%+v", m)
	}
	if callsPerMonth(15, 3) != 8640 || callsPerMonth(5, 3) != 25920 {
		t.Fatal("callsPerMonth must match modelcheck.calls_per_month")
	}

	m = newCheck()
	m.Type, m.ModelProvider = types.StringValue("model"), types.StringValue("openai_compatible")
	m.Model, m.Secret = types.StringValue("llama-3.1-8b"), types.StringValue("LLM_KEY")
	m.URL, m.Stream = types.StringValue("https://llm.acme.com/v1/chat/completions"), types.BoolValue(false)
	m.Interval, m.MaxTTFTMs = types.Int64Value(5), types.Int64Value(800)
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b = mustBody(t, &m)
	if b["stream"] != false || b["url"] == nil || b["max_ttft_ms"] != 800.0 {
		t.Fatalf("body %v", b)
	}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedModelCompat))
	converges(t, cfg, m)
	if m.CallsPerMonth.ValueInt64() != 25920 {
		t.Fatal(m.CallsPerMonth)
	}
}

func TestNewTypesConfigProblems(t *testing.T) {
	str, i64 := types.StringValue, types.Int64Value
	sig := func(edit func(*signingModel)) *signingModel {
		s := nullSigning()
		edit(s)
		return s
	}
	cases := []struct {
		name string
		edit func(*checkModel)
		want []string
	}{
		{"webhook needs url, 15 min", func(m *checkModel) { m.Type, m.Interval = str("webhook"), i64(5) }, []string{"needs url", "every 15 minutes"}},
		{"webhook probe fields", func(m *checkModel) {
			m.Type, m.URL, m.Method, m.Follow = str("webhook"), str("https://h.acme.com/"), str("POST"), types.BoolValue(true)
		}, []string{"method is not used", "follow is not used"}},
		{"webhook reject needs signing", func(m *checkModel) {
			m.Type, m.URL, m.RejectBadSignature = str("webhook"), str("https://h.acme.com/"), types.BoolValue(true)
		}, []string{"reject_bad_signature needs"}},
		{"webhook event tokens and size", func(m *checkModel) {
			m.Type, m.URL = str("webhook"), str("https://h.acme.com/")
			m.Event = jsonOf(jsonObject, `{"a":"{{secret.KEY}}","b":"`+strings.Repeat("x", 9000)+`"}`)
		}, []string{"at most 8 KB", "{{$timestamp}}"}},
		{"webhook builtin tokens ok", func(m *checkModel) {
			m.Type, m.URL = str("webhook"), str("https://h.acme.com/")
			m.Event = jsonOf(jsonObject, `{"id":"{{ $uuid }}","t":"{{$timestamp}}","r":"{{$random}}"}`)
		}, nil},
		{"webhook headers", func(m *checkModel) {
			m.Type, m.URL = str("webhook"), str("https://h.acme.com/")
			m.Headers = types.MapValueMust(types.StringType, map[string]attr.Value{
				"X-OutageMe-Test": str("1"), "X-Key": str("{{secret.K}}")})
		}, []string{"X-Key is a plain value", "X-OutageMe-Test is added"}},
		{"signing per scheme", func(m *checkModel) {
			m.Type, m.URL = str("webhook"), str("https://h.acme.com/")
			m.Signing = sig(func(s *signingModel) { s.Scheme, s.Algo = str("stripe"), str("sha1") })
		}, []string{"signing.algo is not used", "signing.secret is required"}},
		{"signing unknown scheme", func(m *checkModel) {
			m.Type, m.URL = str("webhook"), str("https://h.acme.com/")
			m.Signing = sig(func(s *signingModel) { s.Scheme = str("svix") })
		}, []string{"signing.scheme is one of"}},
		{"signing none takes no secret", func(m *checkModel) {
			m.Type, m.URL = str("webhook"), str("https://h.acme.com/")
			m.Signing = sig(func(s *signingModel) { s.Scheme, s.Secret = str("none"), str("K") })
		}, []string{"signing.secret is not used"}},
		{"hmac template", func(m *checkModel) {
			m.Type, m.URL = str("webhook"), str("https://h.acme.com/")
			m.Signing = sig(func(s *signingModel) {
				s.Scheme, s.Secret, s.Template, s.Encoding = str("hmac"), str("K"), str("v0:{timestamp}:{body}"), str("b64")
			})
		}, []string{"needs signing.timestamp_header", "signing.encoding is hex or base64"}},
		{"hmac template fields", func(m *checkModel) {
			m.Type, m.URL = str("webhook"), str("https://h.acme.com/")
			m.Signing = sig(func(s *signingModel) { s.Scheme, s.Secret, s.Template = str("hmac"), str("K"), str("{method}.{body}") })
		}, []string{"signing.template signs {body}"}},
		{"hmac slack ok", func(m *checkModel) {
			m.Type, m.URL = str("webhook"), str("https://h.acme.com/")
			m.Signing = sig(func(s *signingModel) {
				s.Scheme, s.Secret, s.Template, s.Prefix, s.TimestampHeader = str("hmac"), str("SLACK"),
					str("v0:{timestamp}:{body}"), str("v0="), str("X-Slack-Request-Timestamp")
				s.Header = str("X-Slack-Signature")
			})
			m.RejectBadSignature = types.BoolValue(true)
		}, nil},
		{"signing on http", func(m *checkModel) {
			m.URL, m.Signing = str("https://h.acme.com/"), sig(func(s *signingModel) { s.Scheme = str("none") })
		}, []string{"signing is for webhook"}},
		{"mcp needs url; tools, protocol", func(m *checkModel) {
			m.Type, m.ExpectProtocol = str("mcp"), str("June 2025")
			m.ExpectTools = types.ListValueMust(types.StringType, []attr.Value{str("search"), str(" fetch")})
		}, []string{"needs url", `" fetch" is not a tool name`, "expect_protocol is an MCP protocol version"}},
		{"mcp tool_call", func(m *checkModel) {
			m.Type, m.URL = str("mcp"), str("https://mcp.acme.com/")
			m.ToolCall = &toolCallModel{Name: types.StringNull(), Arguments: jsonOf(jsonObject, `{"k":"{{secret.TOKEN}}"}`),
				Assert: jsonNull(jsonAsserts)}
		}, []string{"tool_call.name is the tool", "can't name a secret"}},
		{"mcp auth checked", func(m *checkModel) {
			m.Type, m.URL = str("mcp"), str("https://mcp.acme.com/")
			m.Auth = nullAuth()
			m.Auth.Kind = str("bearer")
		}, []string{"auth.secret is required"}},
		{"mcp probe fields", func(m *checkModel) {
			m.Type, m.URL, m.Keyword = str("mcp"), str("https://mcp.acme.com/"), str("ok")
		}, []string{"keyword is not used"}},
		{"model needs provider, model, secret", func(m *checkModel) { m.Type = str("model") },
			[]string{"needs model_provider", "needs model,", "needs secret"}},
		{"model bad values", func(m *checkModel) {
			m.Type, m.ModelProvider, m.Model, m.Secret, m.Interval = str("model"), str("mistral"), str(" gpt"), str("my key"), i64(1)
		}, []string{"model_provider is one of", "model is the model id", "secret is an outageme_secret name", "every 5 or 15"}},
		{"model url only for compatible", func(m *checkModel) {
			m.Type, m.ModelProvider, m.Model, m.Secret = str("model"), str("openai"), str("gpt-4o-mini"), str("OPENAI")
			m.URL = str("https://api.openai.com/v1/chat/completions")
		}, []string{"url is only for model_provider openai_compatible"}},
		{"model compatible needs https url", func(m *checkModel) {
			m.Type, m.ModelProvider, m.Model, m.Secret = str("model"), str("openai_compatible"), str("llama"), str("K")
		}, []string{"needs url"}},
		{"model headers, steps", func(m *checkModel) {
			m.Type, m.ModelProvider, m.Model, m.Secret = str("model"), str("gemini"), str("gemini-2.5-flash"), str("K")
			m.Headers = types.MapValueMust(types.StringType, map[string]attr.Value{"a": str("b")})
			m.Steps = stepsValue{StringValue: str(`[{"url":"https://a/"}]`)}
		}, []string{"steps is for api", "headers is not used"}},
		{"model fields on http", func(m *checkModel) {
			m.URL, m.Model, m.Stream = str("https://a.example.com/"), str("x"), types.BoolValue(true)
		}, []string{"model is for model", "stream is for model"}},
		{"unknown provider skips", func(m *checkModel) {
			m.Type, m.ModelProvider, m.Model, m.Secret = str("model"), types.StringUnknown(), str("m"), str("K")
			m.URL = types.StringUnknown()
		}, nil},
	}
	for _, c := range cases {
		m := newCheck()
		c.edit(&m)
		got := configProblems(&m)
		if len(got) != len(c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
			continue
		}
		for i, w := range c.want {
			if !strings.Contains(got[i], w) {
				t.Errorf("%s: got %q want ~%q", c.name, got[i], w)
			}
		}
	}
}

func TestExpectKeepsConfiguredOrder(t *testing.T) {
	i := func(ns ...int64) types.List {
		var vs []attr.Value
		for _, n := range ns {
			vs = append(vs, types.Int64Value(n))
		}
		return types.ListValueMust(types.Int64Type, vs)
	}
	m := newCheck()
	m.Type, m.URL, m.Expect = types.StringValue("webhook"), types.StringValue("https://hooks.acme.com/stripe"), i(204, 200, 204)
	st := stored(t, storedWebhookMin)
	st["expect"] = []any{200.0, 204.0}
	(&checkResource{}).fill(&m, st)
	if !m.Expect.Equal(i(204, 200, 204)) {
		t.Fatalf("the API's sorting is not a change: %s", m.Expect)
	}
	st["expect"] = []any{200.0, 201.0}
	(&checkResource{}).fill(&m, st)
	if !m.Expect.Equal(i(200, 201)) {
		t.Fatalf("a real change shows: %s", m.Expect)
	}
}

func TestJSONTypeSemantics(t *testing.T) {
	ctx := context.Background()
	a := jsonOf(jsonObject, `{"b": [1, 2], "a": {"y": true, "x": null}}`)
	b := jsonOf(jsonObject, `{"a":{"x":null,"y":true},"b":[1,2]}`)
	if eq, _ := a.StringSemanticEquals(ctx, b); !eq {
		t.Fatal("key order and whitespace are not a change")
	}
	if eq, _ := a.StringSemanticEquals(ctx, jsonOf(jsonObject, `{"a":{"x":null,"y":true},"b":[2,1]}`)); eq {
		t.Fatal("list order is a change")
	}
	if eq, _ := a.StringSemanticEquals(ctx, jsonNull(jsonObject)); eq {
		t.Fatal("null is never equal")
	}
	as := jsonOf(jsonAsserts, `[{"op":"exists","path":" $.a ","value":3},{"op":"eq","path":"$.b"}]`)
	st := jsonOf(jsonAsserts, `[{"source":"json","op":"exists","path":"$.a"},{"source":"json","op":"eq","path":"$.b","value":null}]`)
	if eq, _ := as.StringSemanticEquals(ctx, st); !eq {
		t.Fatal("assert defaults are not a change")
	}
	for kind, bad := range map[string][]string{jsonObject: {`[1]`, `nope`, `"s"`}, jsonAsserts: {`{}`, `[1]`}} {
		for _, s := range bad {
			if _, err := parseKind(kind, s); err == nil {
				t.Errorf("%s: want an error for %s", kind, s)
			}
		}
	}
	if (jsonType{kind: jsonObject}).Equal(jsonType{kind: jsonAsserts}) || !(jsonType{kind: jsonObject}).Equal(jsonType{kind: jsonObject}) {
		t.Fatal("type equality is by kind")
	}
}

func TestCallsPerMonthPlan(t *testing.T) {
	ctx := context.Background()
	var sr resource.SchemaResponse
	NewCheckResource().Schema(ctx, resource.SchemaRequest{}, &sr)
	sch := sr.Schema
	plan := func(typ tftypes.Value, interval tftypes.Value, locs tftypes.Value) tfsdk.Plan {
		obj := sch.Type().TerraformType(ctx).(tftypes.Object)
		vals := map[string]tftypes.Value{}
		for k, at := range obj.AttributeTypes {
			vals[k] = tftypes.NewValue(at, nil)
		}
		vals["type"], vals["interval"], vals["locations"] = typ, interval, locs
		vals["calls_per_month"] = tftypes.NewValue(tftypes.Number, tftypes.UnknownValue)
		return tfsdk.Plan{Schema: sch, Raw: tftypes.NewValue(obj, vals)}
	}
	str := func(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }
	num := func(n int) tftypes.Value { return tftypes.NewValue(tftypes.Number, n) }
	list := func(n int) tftypes.Value {
		var items []tftypes.Value
		for i := 0; i < n; i++ {
			items = append(items, str("x"))
		}
		return tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, items)
	}
	unknownNum := tftypes.NewValue(tftypes.Number, tftypes.UnknownValue)
	for _, c := range []struct {
		p    tfsdk.Plan
		want types.Int64
	}{
		{plan(str("model"), num(5), list(4)), types.Int64Value(34560)},
		{plan(str("model"), unknownNum, list(3)), types.Int64Unknown()},
		{plan(str("http"), num(1), list(3)), types.Int64Null()},
		{plan(tftypes.NewValue(tftypes.String, tftypes.UnknownValue), num(5), list(3)), types.Int64Unknown()},
	} {
		req := planmodifier.Int64Request{Plan: c.p, PlanValue: types.Int64Unknown(), Path: path.Root("calls_per_month")}
		resp := &planmodifier.Int64Response{PlanValue: req.PlanValue}
		callsPerMonthPlan{}.PlanModifyInt64(ctx, req, resp)
		if resp.Diagnostics.HasError() || !resp.PlanValue.Equal(c.want) {
			t.Errorf("got %s %v want %s", resp.PlanValue, resp.Diagnostics, c.want)
		}
	}
}
