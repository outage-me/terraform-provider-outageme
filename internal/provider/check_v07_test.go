package provider

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Real output of src/monitor/model.validate (verified = {"acme.com"}) for:
//   storedGRPCMin:   host grpc.acme.com
//   storedGRPCFull:  port 8443, service, metadata with a secret ref, max_ms 800,
//     cert_warn_days 14, interval 1, timeout 5
//   storedGRPCPlain: tls false (port 80, cert_warn_days 0)
//   storedGRPCUpper: headers {"X-Tenant": "probe"}, service " acme.Orders " (what the API
//     does with an upper-case metadata name: lower-cases it)
//   storedBrowserMin:  url https://www.acme.com/
//   storedBrowserFull: pagespeed with every threshold, max_cls 0.1, trend_pct 25, mobile,
//     waterfall 5, interval 30, allow_hosts [cdn.acme.com], timeout 20
//   storedBrowserTxn:  transaction, 10 steps (each action, a fill from a secret), allow_hosts
//     [login.acme.com, acme.okta.com], max_total_ms 20000, interval 60, locations [us-east-1]

const storedGRPCMin = `{"type": "grpc", "host": "grpc.acme.com", "port": 443, "tls": true, "service": "", "headers": {}, "interval": 5, "timeout": 10, "max_ms": 0, "cert_warn_days": 30, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "verified": true, "name": "gRPC grpc.acme.com:443"}`

const storedGRPCFull = `{"type": "grpc", "host": "grpc.acme.com", "port": 8443, "tls": true, "service": "acme.orders.v1.Orders", "headers": {"x-tenant": "probe", "authorization": "Bearer {{secret.GRPC_TOKEN}}"}, "interval": 1, "timeout": 5, "max_ms": 800, "cert_warn_days": 14, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "verified": true, "secret_refs": ["GRPC_TOKEN"], "name": "gRPC grpc.acme.com:8443 acme.orders.v1.Orders"}`

const storedGRPCPlain = `{"type": "grpc", "host": "grpc.acme.com", "port": 80, "tls": false, "service": "", "headers": {}, "interval": 5, "timeout": 10, "max_ms": 0, "cert_warn_days": 0, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "verified": true, "name": "gRPC grpc.acme.com:80"}`

const storedGRPCUpper = `{"type": "grpc", "host": "grpc.acme.com", "port": 443, "tls": true, "service": "acme.Orders", "headers": {"x-tenant": "probe"}, "interval": 5, "timeout": 10, "max_ms": 0, "cert_warn_days": 30, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "verified": true, "name": "gRPC grpc.acme.com:443 acme.Orders"}`

const storedBrowserMin = `{"type": "browser", "mode": "pagespeed", "url": "https://www.acme.com/", "host": "www.acme.com", "scheme": "https", "port": 443, "interval": 15, "locations": ["us-east-1"], "tags": [], "deps": [], "paused": false, "viewport": "desktop", "timeout": 15, "waterfall": 10, "verified": true, "cert_warn_days": 0, "hosts": ["www.acme.com"], "name": "Page speed www.acme.com"}`

const storedBrowserFull = `{"type": "browser", "mode": "pagespeed", "url": "https://www.acme.com/pricing", "host": "www.acme.com", "scheme": "https", "port": 443, "interval": 30, "locations": ["us-east-1"], "tags": [], "deps": [], "paused": false, "viewport": "mobile", "timeout": 20, "waterfall": 5, "verified": true, "cert_warn_days": 0, "max_lcp_ms": 2500, "max_load_ms": 4000, "max_ttfb_ms": 600, "max_bytes": 3000000, "max_requests": 120, "max_cls": 0.1, "trend_pct": 25, "hosts": ["cdn.acme.com", "www.acme.com"], "allow_hosts": ["cdn.acme.com"], "name": "Page speed www.acme.com"}`

const storedBrowserTxn = `{"type": "browser", "mode": "transaction", "url": "https://app.acme.com/login", "host": "app.acme.com", "scheme": "https", "port": 443, "interval": 60, "locations": ["us-east-1"], "tags": [], "deps": [], "paused": false, "viewport": "desktop", "timeout": 15, "waterfall": 10, "verified": true, "cert_warn_days": 0, "max_total_ms": 20000, "steps": [{"action": "fill", "selector": "#email", "value": "probe@acme.com"}, {"action": "fill", "selector": "#password", "value": "{{secret.PROBE_PASSWORD}}", "secret_refs": ["PROBE_PASSWORD"]}, {"action": "press", "key": "Enter", "selector": "#password"}, {"action": "wait_for", "selector": "text=Dashboard", "state": "visible"}, {"action": "wait_for", "ms": 500}, {"action": "click", "name": "open billing", "timeout": 10, "selector": "role=link[name=\"Billing\"]"}, {"action": "goto", "url": "https://billing.acme.com/invoices", "host": "billing.acme.com"}, {"action": "expect_text", "text": "Invoices", "selector": "h1"}, {"action": "expect_url", "contains": "/invoices"}, {"action": "expect_visible", "selector": "[data-testid=invoice-table]"}], "secret_refs": ["PROBE_PASSWORD"], "hosts": ["app.acme.com", "billing.acme.com", "login.acme.com"], "allow_hosts": ["acme.okta.com", "login.acme.com"], "name": "Journey (10 steps) app.acme.com"}`

// userTxnSteps: the same journey as written in a configuration: other key order and
// spacing, no wait_for state (the API's default), no derived host or secret_refs.
const userTxnSteps = `[
  {"selector": " #email ", "action": "fill", "value": "probe@acme.com"},
  {"action": "fill", "selector": "#password", "value": "{{secret.PROBE_PASSWORD}}"},
  {"action": "press", "key": "Enter", "selector": "#password"},
  {"action": "wait_for", "selector": "text=Dashboard"},
  {"action": "wait_for", "ms": 500},
  {"action": "click", "selector": "role=link[name=\"Billing\"]", "name": " open billing", "timeout": 10},
  {"action": "goto", "url": "https://billing.acme.com/invoices"},
  {"action": "expect_text", "text": "Invoices", "selector": "h1"},
  {"action": "expect_url", "contains": "/invoices"},
  {"action": "expect_visible", "selector": "[data-testid=invoice-table]"}
]`

func strList(vs ...string) types.List {
	var out []attr.Value
	for _, v := range vs {
		out = append(out, types.StringValue(v))
	}
	return types.ListValueMust(types.StringType, out)
}

// converges07: what converges06 checks, for the v0.7.0 attributes (steps by meaning).
func converges07(t *testing.T, cfg, st checkModel) {
	t.Helper()
	ctx := context.Background()
	if cfg.Steps.IsNull() != st.Steps.IsNull() {
		t.Errorf("steps: config %s, state %s", cfg.Steps, st.Steps)
	} else if !cfg.Steps.IsNull() {
		if eq, _ := cfg.Steps.StringSemanticEquals(ctx, st.Steps); !eq {
			t.Errorf("steps differ in meaning: config %s, state %s", cfg.Steps, st.Steps)
		}
		cfg.Steps = st.Steps // compared by meaning above
	}
	converges06(t, cfg, st)
	for name, pair := range map[string][2]attr.Value{
		"service": {cfg.Service, st.Service}, "allow_hosts": {cfg.AllowHosts, st.AllowHosts},
	} {
		if !pair[0].Equal(pair[1]) {
			t.Errorf("%s: config %s, state %s", name, pair[0], pair[1])
		}
	}
	// Optional+Computed: the plan modifiers' value (cfg holds the plan) must come back
	for name, pair := range map[string][2]attr.Value{
		"tls": {cfg.TLS, st.TLS}, "cert_warn_days": {cfg.CertWarnDays, st.CertWarnDays},
		"mode": {cfg.Mode, st.Mode}, "viewport": {cfg.Viewport, st.Viewport}, "waterfall": {cfg.Waterfall, st.Waterfall},
		"max_lcp_ms": {cfg.MaxLCPMs, st.MaxLCPMs}, "max_load_ms": {cfg.MaxLoadMs, st.MaxLoadMs},
		"max_ttfb_ms": {cfg.MaxTTFBMs, st.MaxTTFBMs}, "max_bytes": {cfg.MaxBytes, st.MaxBytes},
		"max_requests": {cfg.MaxRequests, st.MaxRequests}, "max_cls": {cfg.MaxCLS, st.MaxCLS},
		"trend_pct": {cfg.TrendPct, st.TrendPct}, "max_total_ms": {cfg.MaxTotalMs, st.MaxTotalMs},
	} {
		if !pair[0].IsUnknown() && !pair[0].Equal(pair[1]) {
			t.Errorf("%s: plan %s, state %s", name, pair[0], pair[1])
		}
	}
	// Optional+Computed without a plan modifier: only a configured value must come back
	for name, pair := range map[string][2]attr.Value{
		"interval": {cfg.Interval, st.Interval}, "timeout": {cfg.Timeout, st.Timeout},
		"locations": {cfg.Locations, st.Locations}, "port": {cfg.Port, st.Port},
	} {
		if !pair[0].IsNull() && !pair[0].IsUnknown() && !pair[0].Equal(pair[1]) {
			t.Errorf("%s: config %s, state %s", name, pair[0], pair[1])
		}
	}
}

func grpcCheck() checkModel {
	m := newCheck()
	m.Type, m.Host = types.StringValue("grpc"), types.StringValue("grpc.acme.com")
	m.Operation = types.StringNull()
	// what the plan modifiers plan when left out
	m.TLS, m.Port, m.CertWarnDays = types.BoolValue(true), types.Int64Value(443), types.Int64Value(30)
	return m
}

func TestGRPCRoundTrip(t *testing.T) {
	// minimal: tls true, port 443, cert_warn_days 30 planned; service "" reads back null
	m := grpcCheck()
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b := mustBody(t, &m)
	if b["type"] != "grpc" || b["host"] != "grpc.acme.com" || b["tls"] != true || b["port"] != 443.0 || b["cert_warn_days"] != 30.0 {
		t.Fatalf("body %v", b)
	}
	for _, k := range []string{"url", "mode", "viewport", "waterfall", "max_lcp_ms", "max_cls", "allow_hosts", "steps", "service"} {
		if _, ok := b[k]; ok {
			t.Fatalf("%s must not be sent: %v", k, b)
		}
	}
	cfg := m
	(&checkResource{}).fill(&m, stored(t, storedGRPCMin))
	converges07(t, cfg, m)
	if !m.Service.IsNull() || !m.Headers.IsNull() || m.Name.ValueString() != "gRPC grpc.acme.com:443" ||
		!m.SecretRefs.IsNull() || !m.Hosts.IsNull() || !m.Mode.IsNull() || !m.MaxCLS.IsNull() {
		t.Fatalf("%+v", m)
	}

	// everything: metadata (lower case) with a secret, a service, port, thresholds
	m = grpcCheck()
	m.Port, m.Service, m.CertWarnDays = types.Int64Value(8443), types.StringValue("acme.orders.v1.Orders"), types.Int64Value(14)
	m.Headers = types.MapValueMust(types.StringType, map[string]attr.Value{
		"x-tenant": types.StringValue("probe"), "authorization": types.StringValue("Bearer {{secret.GRPC_TOKEN}}")})
	m.MaxMs, m.Interval, m.Timeout = types.Int64Value(800), types.Int64Value(1), types.Int64Value(5)
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b = mustBody(t, &m)
	if b["service"] != "acme.orders.v1.Orders" || b["port"] != 8443.0 || b["max_ms"] != 800.0 {
		t.Fatalf("body %v", b)
	}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedGRPCFull))
	converges07(t, cfg, m)
	if !m.SecretRefs.Equal(strList("GRPC_TOKEN")) {
		t.Fatalf("secret_refs %s", m.SecretRefs)
	}

	// plaintext h2c: port 80 and cert_warn_days 0 planned
	m = grpcCheck()
	m.TLS, m.Port, m.CertWarnDays = types.BoolValue(false), types.Int64Value(80), types.Int64Value(0)
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedGRPCPlain))
	converges07(t, cfg, m)

	// a service with surrounding spaces keeps its spelling (the API trims it)
	m = grpcCheck()
	m.Service = types.StringValue(" acme.Orders ")
	m.Headers = types.MapValueMust(types.StringType, map[string]attr.Value{"x-tenant": types.StringValue("probe")})
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedGRPCUpper))
	converges07(t, cfg, m)
	if m.Service.ValueString() != " acme.Orders " {
		t.Fatal(m.Service)
	}
	// ... and the API lower-cases metadata names: an upper-case one is refused at plan time
	if h := stored(t, storedGRPCUpper)["headers"].(map[string]any); h["x-tenant"] != "probe" || len(h) != 1 {
		t.Fatalf("fixture %v", h)
	}
	m = grpcCheck()
	m.Headers = types.MapValueMust(types.StringType, map[string]attr.Value{"X-Tenant": types.StringValue("probe")})
	if p := configProblems(&m); len(p) != 1 || !strings.Contains(p[0], `write "x-tenant"`) {
		t.Fatal(p)
	}

	// import
	imp := checkModel{}
	(&checkResource{}).fill(&imp, stored(t, storedGRPCFull))
	if !imp.TLS.ValueBool() || imp.Port.ValueInt64() != 8443 || imp.CertWarnDays.ValueInt64() != 14 ||
		imp.Service.ValueString() != "acme.orders.v1.Orders" || len(imp.Headers.Elements()) != 2 ||
		!imp.Mode.IsNull() || !imp.Waterfall.IsNull() || !imp.MaxTotalMs.IsNull() || !imp.AllowHosts.IsNull() {
		t.Fatalf("import: %+v", imp)
	}

	// other types: the grpc fields read back as null
	other := checkModel{}
	(&checkResource{}).fill(&other, stored(t, storedGraphQLMin))
	if !other.TLS.IsNull() || !other.CertWarnDays.IsNull() || !other.Service.IsNull() || !other.Mode.IsNull() ||
		!other.MaxLCPMs.IsNull() || !other.MaxCLS.IsNull() || !other.Viewport.IsNull() {
		t.Fatalf("graphql: %+v", other)
	}
}

func browserCheck(u string) checkModel {
	m := newCheck()
	m.Type, m.URL = types.StringValue("browser"), types.StringValue(u)
	m.Operation = types.StringNull()
	// what the plan modifiers plan when left out
	m.Mode, m.Viewport, m.Waterfall = types.StringValue("pagespeed"), types.StringValue("desktop"), types.Int64Value(10)
	zero := types.Int64Value(0)
	m.MaxLCPMs, m.MaxLoadMs, m.MaxTTFBMs, m.MaxBytes, m.MaxRequests, m.TrendPct = zero, zero, zero, zero, zero, zero
	m.MaxTotalMs, m.MaxCLS = zero, types.Float64Value(0)
	return m // host and port: derived from url (null in the configuration)
}

func TestBrowserRoundTrip(t *testing.T) {
	// minimal page speed
	m := browserCheck("https://www.acme.com/")
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b := mustBody(t, &m)
	if b["type"] != "browser" || b["mode"] != "pagespeed" || b["viewport"] != "desktop" || b["waterfall"] != 10.0 ||
		b["max_lcp_ms"] != 0.0 || b["max_cls"] != 0.0 {
		t.Fatalf("body %v", b)
	}
	for _, k := range []string{"tls", "service", "cert_warn_days", "steps", "allow_hosts", "locations", "host", "port"} {
		if _, ok := b[k]; ok {
			t.Fatalf("%s must not be sent: %v", k, b)
		}
	}
	cfg := m
	(&checkResource{}).fill(&m, stored(t, storedBrowserMin))
	converges07(t, cfg, m)
	if !m.Locations.Equal(strList("us-east-1")) || m.Interval.ValueInt64() != 15 || m.Timeout.ValueInt64() != 15 ||
		!m.Hosts.Equal(strList("www.acme.com")) || !m.SecretRefs.IsNull() || !m.CertWarnDays.IsNull() || !m.TLS.IsNull() ||
		m.Host.ValueString() != "www.acme.com" || !m.Steps.IsNull() {
		t.Fatalf("%+v", m)
	}

	// every page-speed threshold
	m = browserCheck("https://www.acme.com/pricing")
	m.Viewport, m.Waterfall, m.Interval, m.Timeout = types.StringValue("mobile"), types.Int64Value(5), types.Int64Value(30), types.Int64Value(20)
	m.MaxLCPMs, m.MaxLoadMs, m.MaxTTFBMs = types.Int64Value(2500), types.Int64Value(4000), types.Int64Value(600)
	m.MaxBytes, m.MaxRequests, m.TrendPct = types.Int64Value(3000000), types.Int64Value(120), types.Int64Value(25)
	m.MaxCLS, m.AllowHosts = types.Float64Value(0.1), strSet("cdn.acme.com")
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b = mustBody(t, &m)
	if b["max_cls"] != 0.1 || b["trend_pct"] != 25.0 || fmt.Sprint(b["allow_hosts"]) != "[cdn.acme.com]" {
		t.Fatalf("body %v", b)
	}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedBrowserFull))
	converges07(t, cfg, m)
	if !m.Hosts.Equal(strList("cdn.acme.com", "www.acme.com")) {
		t.Fatal(m.Hosts)
	}
	// removing a threshold plans 0 (typeInt64Plan), which the API stores as "off" (absent)
	off := stored(t, storedBrowserFull)
	delete(off, "max_lcp_ms")
	delete(off, "max_cls")
	(&checkResource{}).fill(&m, off)
	if m.MaxLCPMs.ValueInt64() != 0 || m.MaxLCPMs.IsNull() || m.MaxCLS.ValueFloat64() != 0 || m.MaxCLS.IsNull() {
		t.Fatalf("%s %s", m.MaxLCPMs, m.MaxCLS)
	}

	// a transaction: steps by meaning, allow_hosts as a set, the API's own location
	m = browserCheck("https://app.acme.com/login")
	m.Mode, m.MaxTotalMs, m.Interval = types.StringValue("transaction"), types.Int64Value(20000), types.Int64Value(60)
	m.Steps = stepsValue{StringValue: types.StringValue(userTxnSteps)}
	m.AllowHosts, m.Locations = strSet("login.acme.com", "acme.okta.com"), strList("us-east-1")
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b = mustBody(t, &m)
	if st, _ := b["steps"].([]any); len(st) != 10 || b["mode"] != "transaction" || b["max_total_ms"] != 20000.0 {
		t.Fatalf("body %v", b)
	}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedBrowserTxn))
	converges07(t, cfg, m)
	if !m.SecretRefs.Equal(strList("PROBE_PASSWORD")) || len(m.Hosts.Elements()) != 3 {
		t.Fatalf("%s %s", m.SecretRefs, m.Hosts)
	}
	// a step changed in the app shows as a diff
	chg := stored(t, storedBrowserTxn)
	chg["steps"].([]any)[3].(map[string]any)["state"] = "attached"
	var again checkModel
	(&checkResource{}).fill(&again, chg)
	if eq, _ := cfg.Steps.StringSemanticEquals(context.Background(), again.Steps); eq {
		t.Fatal("a changed wait_for state must be a diff")
	}

	// import: the API's spelling, without the derived host and secret_refs
	imp := checkModel{}
	(&checkResource{}).fill(&imp, stored(t, storedBrowserTxn))
	if imp.Mode.ValueString() != "transaction" || imp.MaxLCPMs.ValueInt64() != 0 || imp.MaxTotalMs.ValueInt64() != 20000 ||
		!imp.AllowHosts.Equal(strSet("acme.okta.com", "login.acme.com")) || strings.Contains(imp.Steps.ValueString(), "secret_refs") ||
		strings.Contains(imp.Steps.ValueString(), `"host"`) || !strings.Contains(imp.Steps.ValueString(), `"state":"visible"`) {
		t.Fatalf("import: %+v", imp)
	}
}

func TestBrowserStepsCompareByMeaning(t *testing.T) {
	a, err := canonicalSteps(userTxnSteps)
	if err != nil {
		t.Fatal(err)
	}
	raw := stored(t, storedBrowserTxn)["steps"].([]any)
	if b := canonicalJSON(raw); a != b {
		t.Fatalf("\n%s\n%s", a, b)
	}
	if again, _ := canonicalSteps(a); again != a {
		t.Fatal("canonical form is stable")
	}
	// fields an action doesn't keep are not part of its meaning (and are refused at plan time)
	x, _ := canonicalSteps(`[{"action":"goto","url":"https://a.acme.com/","selector":"#x"}]`)
	y, _ := canonicalSteps(`[{"action":"goto","url":"https://a.acme.com/"}]`)
	if x != y {
		t.Fatal(x, y)
	}
	// 25 browser steps fit, 26 don't; api steps stay at 10
	step := `{"action":"wait_for","ms":10}`
	if _, err := parseSteps("[" + strings.TrimSuffix(strings.Repeat(step+",", 25), ",") + "]"); err != nil {
		t.Fatal(err)
	}
	if _, err := parseSteps("[" + strings.TrimSuffix(strings.Repeat(step+",", 26), ",") + "]"); err == nil {
		t.Fatal("26 browser steps")
	}
	api := `{"url":"https://a.acme.com/"}`
	if _, err := parseSteps("[" + strings.TrimSuffix(strings.Repeat(api+",", 11), ",") + "]"); err == nil {
		t.Fatal("11 api steps")
	}
}

func TestV07ConfigProblems(t *testing.T) {
	str, i64, b := types.StringValue, types.Int64Value, types.BoolValue
	hdr := func(kv ...string) types.Map {
		els := map[string]attr.Value{}
		for i := 0; i+1 < len(kv); i += 2 {
			els[kv[i]] = str(kv[i+1])
		}
		return types.MapValueMust(types.StringType, els)
	}
	grpc := func(m *checkModel) { m.Type, m.Host = str("grpc"), str("grpc.acme.com") }
	br := func(m *checkModel) { m.Type, m.URL = str("browser"), str("https://www.acme.com/") }
	txn := func(m *checkModel, steps string) {
		br(m)
		m.Mode, m.Steps = str("transaction"), stepsValue{StringValue: str(steps)}
	}
	cases := []struct {
		name string
		edit func(*checkModel)
		want []string
	}{
		{"grpc ok", grpc, nil},
		{"grpc full ok", func(m *checkModel) {
			grpc(m)
			m.Port, m.Service, m.TLS, m.CertWarnDays = i64(50051), str("acme.Orders"), b(true), i64(365)
			m.Headers, m.MaxMs, m.Interval, m.Timeout = hdr("x-api-key", "{{secret.K}}"), i64(30000), i64(15), i64(30)
		}, nil},
		{"grpc plaintext, cert 0 ok", func(m *checkModel) { grpc(m); m.TLS, m.CertWarnDays = b(false), i64(0) }, nil},
		{"grpc needs host", func(m *checkModel) { m.Type = str("grpc") }, []string{"needs host"}},
		{"grpc host spelling", func(m *checkModel) { grpc(m); m.Host = str("GRPC.acme.com.") }, []string{"lower case"}},
		{"grpc ip host", func(m *checkModel) { grpc(m); m.Host = str("10.0.0.1") }, []string{"not a host name"}},
		{"grpc refuses http fields", func(m *checkModel) {
			grpc(m)
			m.URL, m.Method, m.Body = str("https://grpc.acme.com/"), str("POST"), str("x")
			m.Expect = types.ListValueMust(types.Int64Type, []attr.Value{i64(200)})
			m.Keyword, m.KeywordAbsent, m.Follow = str("ok"), b(true), b(true)
			m.Banner, m.Record, m.Answer = str("x"), str("A"), str("1")
		}, []string{"url is not used", "method is not used", "body is not used", "expect is not used",
			"keyword is not used", "keyword_absent is not used", "follow is not used", "banner is not used",
			"record is not used", "answer is not used"}},
		{"grpc refuses auth and browser fields", func(m *checkModel) {
			grpc(m)
			m.Auth = nullAuth()
			m.Auth.Kind, m.Auth.Secret = str("bearer"), str("T")
			m.Mode, m.MaxCLS = str("pagespeed"), types.Float64Value(0.1)
		}, []string{"auth is for http/mcp/graphql", "max_cls is for browser", "mode is for browser"}},
		{"grpc metadata", func(m *checkModel) {
			grpc(m)
			m.Headers = hdr("X-Tenant", "a", "grpc-timeout", "1S", "te", "x", "Content-Type", "x", "user-agent", "x",
				"host", "x", "bad name", "x", "x-long", strings.Repeat("v", 1025), "x-nl", "a\nb")
		}, []string{"Content-Type is set by gRPC", `write "x-tenant"`, `"bad name" is not a metadata name`,
			"grpc-timeout is set by gRPC", "host is not allowed", "te is set by gRPC", "user-agent is set by gRPC",
			"value of x-long", "value of x-nl"}},
		{"grpc upper-case metadata", func(m *checkModel) { grpc(m); m.Headers = hdr("X-Tenant", "a") },
			[]string{`gRPC metadata names are lower case: write "x-tenant"`}},
		{"grpc too much metadata", func(m *checkModel) {
			grpc(m)
			var kv []string
			for i := 0; i < 11; i++ {
				kv = append(kv, fmt.Sprintf("x-%d", i), "v")
			}
			m.Headers = hdr(kv...)
		}, []string{"up to 10 metadata"}},
		{"grpc service", func(m *checkModel) { grpc(m); m.Service = str("my service") }, []string{"service is a gRPC service name"}},
		{"grpc service token", func(m *checkModel) { grpc(m); m.Service = str("{{secret.X}}") }, []string{"service is a gRPC service name"}},
		{"grpc service long", func(m *checkModel) { grpc(m); m.Service = str(strings.Repeat("a", 201)) }, []string{"at most 200"}},
		{"grpc cert without tls", func(m *checkModel) { grpc(m); m.TLS, m.CertWarnDays = b(false), i64(30) },
			[]string{"cert_warn_days needs tls"}},
		{"grpc cert unknown tls skips", func(m *checkModel) { grpc(m); m.TLS, m.CertWarnDays = types.BoolUnknown(), i64(30) }, nil},
		{"grpc ranges", func(m *checkModel) {
			grpc(m)
			m.Port, m.CertWarnDays, m.Interval, m.Timeout, m.MaxMs = i64(0), i64(366), i64(30), i64(31), i64(30001)
		}, []string{"port is 1 to 65535", "cert_warn_days is 0 to 365", "every 1, 5 or 15", "timeout is 1 to 30", "max_ms is 0 to 30000"}},
		{"grpc fields on http", func(m *checkModel) {
			m.URL, m.TLS, m.Service, m.CertWarnDays = str("https://a.example.com/"), b(true), str("x"), i64(1)
		}, []string{"cert_warn_days is for grpc", "service is for grpc", "tls is for grpc"}},

		{"browser ok", br, nil},
		{"browser full ok", func(m *checkModel) {
			br(m)
			m.Viewport, m.Waterfall, m.Interval, m.Timeout = str("mobile"), i64(20), i64(60), i64(30)
			m.MaxLCPMs, m.MaxLoadMs, m.MaxTTFBMs, m.MaxTotalMs = i64(60000), i64(1), i64(0), i64(60000)
			m.MaxBytes, m.MaxRequests, m.TrendPct = i64(200*1024*1024), i64(5000), i64(10)
			m.MaxCLS, m.AllowHosts = types.Float64Value(0.125), strSet("login.acme.com", "acme.okta.com")
			m.Locations = strList("us-east-1", "eu-west-2") // the API decides
		}, nil},
		{"browser needs url", func(m *checkModel) { m.Type = str("browser") }, []string{"needs url"}},
		{"browser url", func(m *checkModel) { br(m); m.URL = str("ftp://www.acme.com/") }, []string{"must start with http"}},
		{"browser url creds", func(m *checkModel) { br(m); m.URL = str("https://u:p@www.acme.com/") }, []string{"no credentials"}},
		{"browser url token", func(m *checkModel) { br(m); m.URL = str("https://www.acme.com/{{x}}") }, []string{"URL is fixed"}},
		{"browser refuses http fields", func(m *checkModel) {
			br(m)
			m.Method, m.Headers, m.MaxMs, m.Host, m.Port = str("GET"), hdr("a", "b"), i64(1), str("www.acme.com"), i64(443)
		}, []string{"method is not used", "headers is not used", "max_ms is not used", "host is not used", "port is not used"}},
		{"browser enums", func(m *checkModel) { br(m); m.Mode, m.Viewport = str("api"), str("tablet") },
			[]string{"mode is pagespeed or transaction", "viewport is desktop or mobile"}},
		{"browser interval", func(m *checkModel) { br(m); m.Interval = i64(5) }, []string{"every 15, 30 or 60"}},
		{"browser ranges", func(m *checkModel) {
			br(m)
			m.Waterfall, m.Timeout, m.MaxLCPMs, m.MaxBytes = i64(0), i64(0), i64(60001), i64(-1)
			m.MaxRequests, m.MaxTotalMs = i64(5001), i64(60001)
		}, []string{"timeout is 1 to 30", "waterfall is 1 to 20", "max_lcp_ms is 0 to 60000", "max_bytes is 0 to",
			"max_requests is 0 to 5000", "max_total_ms is 0 to 60000"}},
		{"browser cls decimals", func(m *checkModel) { br(m); m.MaxCLS = types.Float64Value(0.1234) }, []string{"at most 3 decimals"}},
		{"browser cls range", func(m *checkModel) { br(m); m.MaxCLS = types.Float64Value(10.5) }, []string{"max_cls is 0 to 10"}},
		{"browser trend small", func(m *checkModel) { br(m); m.TrendPct = i64(5) }, []string{"trend_pct is 10 to 500"}},
		{"browser trend 0 ok", func(m *checkModel) { br(m); m.TrendPct = i64(0) }, nil},
		{"browser trend on transaction", func(m *checkModel) {
			txn(m, `[{"action":"click","selector":"#a"}]`)
			m.TrendPct = i64(20)
		}, []string{"trend_pct is for page-speed"}},
		{"browser allow_hosts", func(m *checkModel) {
			br(m)
			m.AllowHosts = strSet("Login.Okta.com", "a.acme.com", "b.acme.com", "c.acme.com", "d.acme.com", "e.acme.com.")
		}, []string{"up to 5 host names", `"Login.Okta.com" in lower case`, `"e.acme.com." in lower case`}},
		{"browser transaction needs steps", func(m *checkModel) { br(m); m.Mode = str("transaction") }, []string{"needs steps"}},
		{"browser pagespeed refuses steps", func(m *checkModel) {
			br(m)
			m.Steps = stepsValue{StringValue: str(`[{"action":"click","selector":"#a"}]`)}
		}, []string{"steps are for transaction checks"}},
		{"browser api-style steps", func(m *checkModel) { txn(m, `[{"url":"https://www.acme.com/"}]`) },
			[]string{"a browser step has an action"}},
		{"browser every action ok", func(m *checkModel) { txn(m, userTxnSteps) }, nil},
		{"browser step problems", func(m *checkModel) {
			txn(m, `[
			  {"action":"hover","selector":"#a"},
			  {"action":"goto","url":"https://www.acme.com/","selector":"#x","script":"alert(1)"},
			  {"action":"click"},
			  {"action":"click","selector":"internal:control=enter-frame"},
			  {"action":"fill","selector":"#p","value":"{{token}}"},
			  {"action":"press","key":"Ctrl+a"},
			  {"action":"wait_for","selector":"#a","state":"gone","ms":5},
			  {"action":"wait_for","ms":20000},
			  {"action":"expect_text","text":"a\nb"},
			  {"action":"expect_url"},
			  {"action":"click","selector":"#a","timeout":31,"name":"`+strings.Repeat("n", 41)+`"},
			  {"action":"goto","url":"https://www.acme.com/{{x}}"}
			]`)
		}, []string{"step 1: action is one of", `step 2: unknown field "script"`, "step 2: goto doesn't use selector",
			"step 3: give a selector", `step 4: selector engine "internal:control" is not allowed`,
			"step 5: a fill value may use {{secret.NAME}}", "step 6: key is a key name", "step 7: state is one of",
			"step 7: wait_for takes a selector (and state) or ms", "step 8: wait for a selector, or a number of ms",
			"step 9: the text is one line", "step 10: give the URL part", "step 11: the name is at most 40",
			"step 11: timeout is 1 to 30", "step 12: the URL is fixed"}},
		{"browser fields on http", func(m *checkModel) {
			m.URL, m.Mode, m.Waterfall, m.AllowHosts = str("https://a.example.com/"), str("pagespeed"), i64(10), strSet("a.example.com")
		}, []string{"allow_hosts is for browser", "mode is for browser", "waterfall is for browser"}},
		{"api refuses browser steps", func(m *checkModel) {
			m.Type, m.Steps = str("api"), stepsValue{StringValue: str(`[{"action":"goto","url":"https://a.acme.com/"}]`)}
		}, []string{"action is a browser step field"}},
		{"unknown steps skip", func(m *checkModel) {
			br(m)
			m.Mode, m.Steps = str("transaction"), stepsValue{StringValue: types.StringUnknown()}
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

func TestV07PlanModifiers(t *testing.T) {
	ctx := context.Background()
	var sr resource.SchemaResponse
	NewCheckResource().Schema(ctx, resource.SchemaRequest{}, &sr)
	sch := sr.Schema
	obj := sch.Type().TerraformType(ctx).(tftypes.Object)
	raw := func(set map[string]tftypes.Value) tftypes.Value {
		vals := map[string]tftypes.Value{}
		for k, at := range obj.AttributeTypes {
			vals[k] = tftypes.NewValue(at, nil)
		}
		for k, v := range set {
			vals[k] = v
		}
		return tftypes.NewValue(obj, vals)
	}
	str := func(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }
	boolV := func(v bool) tftypes.Value { return tftypes.NewValue(tftypes.Bool, v) }
	unkStr := tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	unkBool := tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue)
	cfg := func(set map[string]tftypes.Value) (tfsdk.Config, tfsdk.Plan) {
		r := raw(set)
		return tfsdk.Config{Schema: sch, Raw: r}, tfsdk.Plan{Schema: sch, Raw: r}
	}
	grpcT := map[string]tftypes.Value{"type": str("grpc")}
	plain := map[string]tftypes.Value{"type": str("grpc"), "tls": boolV(false)}
	tlsUnk := map[string]tftypes.Value{"type": str("grpc"), "tls": unkBool}
	http := map[string]tftypes.Value{}
	browser := map[string]tftypes.Value{"type": str("browser")}
	api := map[string]tftypes.Value{"type": str("api")}
	unkType := map[string]tftypes.Value{"type": unkStr}

	// int modifiers: the prior plan value is 7, to show what is left alone
	ints := []struct {
		name string
		mod  planmodifier.Int64
		set  map[string]tftypes.Value
		want types.Int64
	}{
		{"port grpc", grpcTLSPlan{tls: 443, plain: 80}, grpcT, types.Int64Value(443)},
		{"port h2c", grpcTLSPlan{tls: 443, plain: 80}, plain, types.Int64Value(80)},
		{"port tls unknown", grpcTLSPlan{tls: 443, plain: 80}, tlsUnk, types.Int64Unknown()},
		{"port http left alone", grpcTLSPlan{tls: 443, plain: 80}, http, types.Int64Value(7)},
		{"port type unknown left alone", grpcTLSPlan{tls: 443, plain: 80}, unkType, types.Int64Value(7)},
		{"cert grpc", grpcTLSPlan{tls: 30, plain: 0, nullElsewhere: true}, grpcT, types.Int64Value(30)},
		{"cert h2c", grpcTLSPlan{tls: 30, plain: 0, nullElsewhere: true}, plain, types.Int64Value(0)},
		{"cert http", grpcTLSPlan{tls: 30, plain: 0, nullElsewhere: true}, http, types.Int64Null()},
		{"cert type unknown", grpcTLSPlan{tls: 30, plain: 0, nullElsewhere: true}, unkType, types.Int64Unknown()},
		{"max_total_ms api", typeInt64Plan{map[string]int64{"api": 0, "browser": 0}}, api, types.Int64Value(0)},
		{"max_total_ms browser", typeInt64Plan{map[string]int64{"api": 0, "browser": 0}}, browser, types.Int64Value(0)},
		{"max_total_ms http", typeInt64Plan{map[string]int64{"api": 0, "browser": 0}}, http, types.Int64Null()},
		{"waterfall browser", typeInt64Plan{map[string]int64{"browser": 10}}, browser, types.Int64Value(10)},
		{"waterfall unknown", typeInt64Plan{map[string]int64{"browser": 10}}, unkType, types.Int64Unknown()},
	}
	for _, c := range ints {
		c1, p1 := cfg(c.set)
		req := planmodifier.Int64Request{Config: c1, Plan: p1, ConfigValue: types.Int64Null(), PlanValue: types.Int64Value(7)}
		resp := &planmodifier.Int64Response{PlanValue: req.PlanValue}
		c.mod.PlanModifyInt64(ctx, req, resp)
		if resp.Diagnostics.HasError() || !resp.PlanValue.Equal(c.want) {
			t.Errorf("%s: got %s want %s %v", c.name, resp.PlanValue, c.want, resp.Diagnostics)
		}
	}
	// a configured value is left alone
	c1, p1 := cfg(map[string]tftypes.Value{"type": str("grpc"), "port": tftypes.NewValue(tftypes.Number, 50051)})
	ireq := planmodifier.Int64Request{Config: c1, Plan: p1, ConfigValue: types.Int64Value(50051), PlanValue: types.Int64Value(50051)}
	iresp := &planmodifier.Int64Response{PlanValue: ireq.PlanValue}
	grpcTLSPlan{tls: 443, plain: 80}.PlanModifyInt64(ctx, ireq, iresp)
	if iresp.PlanValue.ValueInt64() != 50051 {
		t.Fatal("a configured port stays")
	}

	for _, c := range []struct {
		set  map[string]tftypes.Value
		want types.Bool
	}{{grpcT, types.BoolValue(true)}, {http, types.BoolNull()}, {browser, types.BoolNull()}, {unkType, types.BoolUnknown()}} {
		c1, p1 := cfg(c.set)
		req := planmodifier.BoolRequest{Config: c1, Plan: p1, ConfigValue: types.BoolNull(), PlanValue: types.BoolUnknown()}
		resp := &planmodifier.BoolResponse{PlanValue: req.PlanValue}
		typeBoolDefaultPlan{"grpc", true}.PlanModifyBool(ctx, req, resp)
		if !resp.PlanValue.Equal(c.want) {
			t.Errorf("tls %v: got %s want %s", c.set, resp.PlanValue, c.want)
		}
	}
	for _, c := range []struct {
		set  map[string]tftypes.Value
		want types.String
	}{{browser, types.StringValue("pagespeed")}, {grpcT, types.StringNull()}, {unkType, types.StringUnknown()}} {
		c1, p1 := cfg(c.set)
		req := planmodifier.StringRequest{Config: c1, Plan: p1, ConfigValue: types.StringNull(), PlanValue: types.StringUnknown()}
		resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}
		typeStringPlan{"browser", "pagespeed"}.PlanModifyString(ctx, req, resp)
		if !resp.PlanValue.Equal(c.want) {
			t.Errorf("mode %v: got %s want %s", c.set, resp.PlanValue, c.want)
		}
	}
	for _, c := range []struct {
		set  map[string]tftypes.Value
		want types.Float64
	}{{browser, types.Float64Value(0)}, {http, types.Float64Null()}, {unkType, types.Float64Unknown()}} {
		c1, p1 := cfg(c.set)
		req := planmodifier.Float64Request{Config: c1, Plan: p1, ConfigValue: types.Float64Null(), PlanValue: types.Float64Unknown()}
		resp := &planmodifier.Float64Response{PlanValue: req.PlanValue}
		typeFloat64Plan{"browser", 0}.PlanModifyFloat64(ctx, req, resp)
		if !resp.PlanValue.Equal(c.want) {
			t.Errorf("max_cls %v: got %s want %s", c.set, resp.PlanValue, c.want)
		}
	}
}
