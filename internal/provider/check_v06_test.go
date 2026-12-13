package provider

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Real output of src/monitor/model.validate (verified = {"acme.com"}) for:
//   storedDNSAll:  resolvers [quad9, google, cloudflare, opendns], authoritative, dnssec
//   storedDNSWarn: resolvers ["Google ", "cloudflare"], dnssec, sig_warn_days 14, authoritative false
//   storedDNSPlain: no modes; storedDNSTrue: resolvers true (the app's "all")
//   storedGraphQLMin: query "  { viewer { id } }\n"
//   storedGraphQLFull: two operations, operation_name Viewer, variables, headers with a
//     secret ref, expect [204, 200], max_ms, assert without source, interval 1
//   storedGraphQLMutation: allow_mutation, auth bearer

const storedDNSAll = `{"type": "dns", "interval": 5, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "host": "www.acme.com", "record": "A", "answer": "203.0.113.7", "resolvers": ["cloudflare", "google", "quad9", "opendns"], "authoritative": true, "dnssec": true, "sig_warn_days": 7, "name": "www.acme.com A", "verified": true}`

const storedDNSWarn = `{"type": "dns", "interval": 5, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "host": "acme.com", "record": "MX", "answer": "", "resolvers": ["cloudflare", "google"], "dnssec": true, "sig_warn_days": 14, "name": "acme.com MX", "verified": true}`

const storedDNSPlain = `{"type": "dns", "interval": 5, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "host": "acme.com", "record": "TXT", "answer": "", "name": "acme.com TXT", "verified": true}`

const storedDNSTrue = `{"type": "dns", "interval": 5, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "host": "acme.com", "record": "A", "answer": "", "resolvers": ["cloudflare", "google", "quad9", "opendns"], "name": "acme.com A", "verified": true}`

const storedGraphQLMin = `{"type": "graphql", "url": "https://api.acme.com/graphql", "host": "api.acme.com", "scheme": "https", "port": 443, "interval": 5, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "query": "{ viewer { id } }", "variables": {}, "operation": "query", "headers": {}, "expect": [], "max_ms": 0, "cert_warn_days": 30, "verified": true, "name": "GraphQL query api.acme.com"}`

const storedGraphQLFull = `{"type": "graphql", "url": "https://api.acme.com/graphql", "host": "api.acme.com", "scheme": "https", "port": 443, "interval": 1, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "query": "query Viewer($n: Int) { viewer { id items(first: $n) { id } } }\nmutation Ping { ping }", "variables": {"n": 5, "a": {"z": 1, "b": true}}, "operation": "query", "headers": {"X-Client": "terraform", "Authorization": "Bearer {{secret.GQL_TOKEN}}"}, "expect": [200, 204], "max_ms": 1500, "cert_warn_days": 30, "verified": true, "operation_name": "Viewer", "assert": [{"source": "json", "op": "exists", "path": "$.data.viewer.id"}, {"source": "json", "op": "eq", "path": "$.data.viewer.items[0].id", "value": "x"}], "secret_refs": ["GQL_TOKEN"], "name": "GraphQL Viewer api.acme.com"}`

const storedGraphQLMutation = `{"type": "graphql", "url": "https://api.acme.com/graphql", "host": "api.acme.com", "scheme": "https", "port": 443, "interval": 5, "timeout": 10, "locations": ["us-east-1", "eu-west-2", "ap-southeast-1"], "tags": [], "deps": [], "paused": false, "query": "mutation { touch(id: \"t1\") { ok } }", "variables": {}, "operation": "mutation", "headers": {}, "expect": [], "max_ms": 0, "cert_warn_days": 30, "verified": true, "allow_mutation": true, "auth": {"kind": "bearer", "secret": "GQL_TOKEN"}, "secret_refs": ["GQL_TOKEN"], "name": "GraphQL mutation api.acme.com"}`

func strSet(vs ...string) types.Set {
	var out []attr.Value
	for _, v := range vs {
		out = append(out, types.StringValue(v))
	}
	return types.SetValueMust(types.StringType, out)
}

// converges06: what converges checks, for the v0.6.0 attributes.
func converges06(t *testing.T, cfg, st checkModel) {
	t.Helper()
	converges(t, cfg, st)
	ctx := context.Background()
	semantic := func(a, b jsonValue) bool {
		if a.IsNull() || b.IsNull() {
			return a.IsNull() == b.IsNull()
		}
		eq, _ := a.StringSemanticEquals(ctx, b)
		return eq
	}
	if !semantic(cfg.Variables, st.Variables) || !semantic(cfg.Assert, st.Assert) {
		t.Errorf("variables/assert: config %s %s, state %s %s", cfg.Variables, cfg.Assert, st.Variables, st.Assert)
	}
	for name, pair := range map[string][2]attr.Value{
		"resolvers": {cfg.Resolvers, st.Resolvers}, "query": {cfg.Query, st.Query},
		"operation_name": {cfg.OperationName, st.OperationName},
	} {
		if !pair[0].Equal(pair[1]) {
			t.Errorf("%s: config %s, state %s", name, pair[0], pair[1])
		}
	}
	// Optional+Computed: the plan modifiers' value (cfg holds the plan) must come back
	for name, pair := range map[string][2]attr.Value{
		"authoritative": {cfg.Authoritative, st.Authoritative}, "dnssec": {cfg.DNSSEC, st.DNSSEC},
		"sig_warn_days": {cfg.SigWarnDays, st.SigWarnDays}, "allow_mutation": {cfg.AllowMutation, st.AllowMutation},
		"operation": {cfg.Operation, st.Operation}, "expect": {cfg.Expect, st.Expect},
		"headers": {cfg.Headers, st.Headers},
	} {
		if !pair[0].IsUnknown() && !pair[0].Equal(pair[1]) {
			t.Errorf("%s: plan %s, state %s", name, pair[0], pair[1])
		}
	}
}

func dnsCheck() checkModel {
	m := newCheck()
	m.Type, m.Host = types.StringValue("dns"), types.StringValue("www.acme.com")
	m.Record, m.Answer = types.StringValue("A"), types.StringValue("203.0.113.7")
	m.Authoritative, m.DNSSEC = types.BoolValue(false), types.BoolValue(false) // typeBoolPlan
	m.Operation = types.StringNull()                                           // operationPlan
	return m
}

func TestDNSModesRoundTrip(t *testing.T) {
	// every mode, resolvers in any order, sig_warn_days left out (planned as 7)
	m := dnsCheck()
	m.Resolvers = strSet("quad9", "google", "cloudflare", "opendns")
	m.Authoritative, m.DNSSEC, m.SigWarnDays = types.BoolValue(true), types.BoolValue(true), types.Int64Value(7)
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b := mustBody(t, &m)
	rs, _ := b["resolvers"].([]any)
	if len(rs) != 4 || b["authoritative"] != true || b["dnssec"] != true || b["sig_warn_days"] != 7.0 {
		t.Fatalf("body %v", b)
	}
	for _, k := range []string{"query", "variables", "assert", "allow_mutation", "operation", "operation_name"} {
		if _, ok := b[k]; ok {
			t.Fatalf("%s must not be sent: %v", k, b)
		}
	}
	cfg := m
	(&checkResource{}).fill(&m, stored(t, storedDNSAll))
	converges06(t, cfg, m)
	if !m.Resolvers.Equal(strSet("cloudflare", "google", "quad9", "opendns")) || m.SigWarnDays.ValueInt64() != 7 {
		t.Fatalf("%s %s", m.Resolvers, m.SigWarnDays)
	}

	// two resolvers, sig_warn_days 14, authoritative written as false
	m = dnsCheck()
	m.Host, m.Record, m.Answer = types.StringValue("acme.com"), types.StringValue("MX"), types.StringNull()
	m.Resolvers, m.DNSSEC, m.SigWarnDays = strSet("google", "cloudflare"), types.BoolValue(true), types.Int64Value(14)
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedDNSWarn))
	converges06(t, cfg, m)
	if m.Authoritative.ValueBool() || m.Authoritative.IsNull() {
		t.Fatal("an unset mode reads back as false on a dns check")
	}

	// no modes: false, false, null, null
	m = dnsCheck()
	m.Host, m.Record, m.Answer = types.StringValue("acme.com"), types.StringValue("TXT"), types.StringNull()
	b = mustBody(t, &m)
	if _, ok := b["resolvers"]; ok || b["sig_warn_days"] != nil {
		t.Fatalf("body %v", b)
	}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedDNSPlain))
	converges06(t, cfg, m)
	if !m.Resolvers.IsNull() || !m.SigWarnDays.IsNull() || m.DNSSEC.ValueBool() || m.DNSSEC.IsNull() {
		t.Fatalf("%+v", m)
	}

	// import of a check the app created with "all": the four, as a set
	imp := checkModel{}
	(&checkResource{}).fill(&imp, stored(t, storedDNSTrue))
	if !imp.Resolvers.Equal(strSet("opendns", "quad9", "google", "cloudflare")) || imp.Authoritative.ValueBool() ||
		imp.Authoritative.IsNull() || !imp.SigWarnDays.IsNull() || !imp.Query.IsNull() || !imp.Variables.IsNull() ||
		!imp.AllowMutation.IsNull() || !imp.Operation.IsNull() {
		t.Fatalf("import: %+v", imp)
	}

	// other types: the dns and graphql fields read back as null
	other := checkModel{}
	(&checkResource{}).fill(&other, stored(t, storedWebhookMin))
	if !other.Authoritative.IsNull() || !other.DNSSEC.IsNull() || !other.Resolvers.IsNull() ||
		!other.AllowMutation.IsNull() || !other.Assert.IsNull() || !other.Variables.IsNull() {
		t.Fatalf("webhook: %+v", other)
	}
}

func graphqlCheck() checkModel {
	m := newCheck()
	m.Type, m.URL = types.StringValue("graphql"), types.StringValue("https://api.acme.com/graphql")
	m.AllowMutation = types.BoolValue(false) // typeBoolPlan
	return m
}

func TestGraphQLRoundTrip(t *testing.T) {
	// a heredoc query keeps its spelling; the API's {} variables read back as unset
	m := graphqlCheck()
	m.Query = types.StringValue("  { viewer { id } }\n")
	m.Operation = types.StringValue("query")
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b := mustBody(t, &m)
	if b["query"] != "  { viewer { id } }\n" || b["allow_mutation"] != false {
		t.Fatalf("body %v", b)
	}
	for _, k := range []string{"variables", "assert", "operation", "operation_name", "resolvers", "dnssec", "authoritative"} {
		if _, ok := b[k]; ok {
			t.Fatalf("%s must not be sent: %v", k, b)
		}
	}
	cfg := m
	(&checkResource{}).fill(&m, stored(t, storedGraphQLMin))
	converges06(t, cfg, m)
	if m.Query.ValueString() != cfg.Query.ValueString() || !m.Variables.IsNull() || m.Interval.ValueInt64() != 5 ||
		m.Name.ValueString() != "GraphQL query api.acme.com" || !m.Headers.IsNull() {
		t.Fatalf("%+v", m)
	}
	// a query changed in the app shows as a diff
	chg := stored(t, storedGraphQLMin)
	chg["query"] = "{ viewer { name } }"
	(&checkResource{}).fill(&m, chg)
	if m.Query.ValueString() != "{ viewer { name } }" {
		t.Fatal(m.Query)
	}

	// everything
	m = graphqlCheck()
	m.Query = types.StringValue("query Viewer($n: Int) { viewer { id items(first: $n) { id } } }\nmutation Ping { ping }\n")
	m.OperationName, m.Operation = types.StringValue("Viewer"), types.StringValue("query")
	m.Variables = jsonOf(jsonObject, `{"n": 5, "a": {"z": 1, "b": true}}`)
	m.Headers = types.MapValueMust(types.StringType, map[string]attr.Value{
		"X-Client": types.StringValue("terraform"), "Authorization": types.StringValue("Bearer {{secret.GQL_TOKEN}}")})
	m.Expect = types.ListValueMust(types.Int64Type, []attr.Value{types.Int64Value(204), types.Int64Value(200)})
	m.MaxMs, m.Interval = types.Int64Value(1500), types.Int64Value(1)
	m.Assert = jsonOf(jsonAsserts, `[{"op":"exists","path":" $.data.viewer.id "},{"source":"json","op":"eq","path":"$.data.viewer.items[0].id","value":"x"}]`)
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b = mustBody(t, &m)
	vars, _ := b["variables"].(map[string]any)
	as, _ := b["assert"].([]any)
	if vars["n"] != 5.0 || len(as) != 2 || b["operation_name"] != "Viewer" || b["max_ms"] != 1500.0 {
		t.Fatalf("body %v", b)
	}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedGraphQLFull))
	converges06(t, cfg, m)
	if m.Variables.ValueString() != cfg.Variables.ValueString() || m.Assert.ValueString() != cfg.Assert.ValueString() {
		t.Fatal("equal JSON keeps the configured spelling")
	}
	// import: the API's spelling
	imp := checkModel{}
	(&checkResource{}).fill(&imp, stored(t, storedGraphQLFull))
	if imp.Variables.ValueString() != `{"a":{"b":true,"z":1},"n":5}` || imp.Operation.ValueString() != "query" ||
		!strings.Contains(imp.Assert.ValueString(), `"source":"json"`) || imp.AllowMutation.ValueBool() ||
		imp.OperationName.ValueString() != "Viewer" {
		t.Fatalf("import: %+v", imp)
	}

	// a mutation, with auth
	m = graphqlCheck()
	m.Query, m.Operation = types.StringValue(`mutation { touch(id: "t1") { ok } }`), types.StringValue("mutation")
	m.AllowMutation = types.BoolValue(true)
	a := nullAuth()
	a.Kind, a.Secret = types.StringValue("bearer"), types.StringValue("GQL_TOKEN")
	m.Auth = a
	if p := configProblems(&m); len(p) != 0 {
		t.Fatal(p)
	}
	b = mustBody(t, &m)
	if b["allow_mutation"] != true || b["auth"] == nil {
		t.Fatalf("body %v", b)
	}
	cfg = m
	(&checkResource{}).fill(&m, stored(t, storedGraphQLMutation))
	converges06(t, cfg, m)
}

func TestGraphQLOperationsMatchServer(t *testing.T) {
	// graphqlcheck.operations() on the same documents
	const want = `[["{ viewer { id } }", [["query", ""]]], ["query { a }", [["query", ""]]], ["query Viewer($n: Int = 3) { viewer { items(first: $n) { id } } }", [["query", "Viewer"]]], ["mutation Ping { ping }\nquery Q { a }", [["mutation", "Ping"], ["query", "Q"]]], ["subscription OnEvent { event { id } }", [["subscription", "OnEvent"]]], ["fragment F on User { id }\nquery Me { me { ...F } }", [["query", "Me"]]], ["# mutation { x }\n{ a }", [["query", ""]]], ["query { a(s: \"mutation { x }\") }", [["query", ""]]], ["query { a(s: \"\"\"\nmutation M { x }\n\"\"\") }", [["query", ""]]], ["query A($i: In = {x: 1}) { a }", [["query", "A"]]], ["query @dir { a }", [["query", "dir"]]], ["", []], ["fragment F on T { a }", []], ["query A { a } } mutation B { b }", [["query", "A"], ["mutation", "B"]]]]`
	var cases [][2]json.RawMessage
	if err := json.Unmarshal([]byte(want), &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		var doc string
		var ops [][2]string
		_ = json.Unmarshal(c[0], &doc)
		_ = json.Unmarshal(c[1], &ops)
		var got [][2]string
		for _, o := range gqlOperations(doc) {
			got = append(got, [2]string{o.kind, o.name})
		}
		if len(got) != len(ops) || (len(got) > 0 && !reflect.DeepEqual(got, ops)) {
			t.Errorf("%q: got %v want %v", doc, got, ops)
		}
	}
}

func TestV06ConfigProblems(t *testing.T) {
	str, i64, b := types.StringValue, types.Int64Value, types.BoolValue
	gql := func(m *checkModel, q string) {
		m.Type, m.URL, m.Query = str("graphql"), str("https://api.acme.com/graphql"), str(q)
	}
	cases := []struct {
		name string
		edit func(*checkModel)
		want []string
	}{
		{"dns all modes ok", func(m *checkModel) {
			m.Type, m.Host, m.Resolvers = str("dns"), str("acme.com"), strSet("google", "quad9")
			m.Authoritative, m.DNSSEC, m.SigWarnDays = b(true), b(true), i64(30)
		}, nil},
		{"dns one resolver", func(m *checkModel) {
			m.Type, m.Host, m.Resolvers = str("dns"), str("acme.com"), strSet("google")
		}, []string{"at least 2 of cloudflare, google, quad9, opendns"}},
		{"dns unknown and mis-cased resolvers", func(m *checkModel) {
			m.Type, m.Host, m.Resolvers = str("dns"), str("acme.com"), strSet("Google", "nextdns", "quad9")
		}, []string{`"Google" is not one of`, `"nextdns" is not one of`}},
		{"dns empty resolvers", func(m *checkModel) {
			m.Type, m.Host, m.Resolvers = str("dns"), str("acme.com"), strSet()
		}, []string{"at least 2"}},
		{"sig_warn_days needs dnssec", func(m *checkModel) {
			m.Type, m.Host, m.SigWarnDays = str("dns"), str("acme.com"), i64(7)
		}, []string{"sig_warn_days needs dnssec"}},
		{"sig_warn_days with dnssec false", func(m *checkModel) {
			m.Type, m.Host, m.SigWarnDays, m.DNSSEC = str("dns"), str("acme.com"), i64(7), b(false)
		}, []string{"sig_warn_days needs dnssec"}},
		{"sig_warn_days range", func(m *checkModel) {
			m.Type, m.Host, m.SigWarnDays, m.DNSSEC = str("dns"), str("acme.com"), i64(31), b(true)
		}, []string{"sig_warn_days is 1 to 30"}},
		{"sig_warn_days 0", func(m *checkModel) {
			m.Type, m.Host, m.SigWarnDays, m.DNSSEC = str("dns"), str("acme.com"), i64(0), b(true)
		}, []string{"sig_warn_days is 1 to 30"}},
		{"dnssec unknown skips", func(m *checkModel) {
			m.Type, m.Host, m.SigWarnDays, m.DNSSEC = str("dns"), str("acme.com"), i64(7), types.BoolUnknown()
		}, nil},
		{"dns modes on http", func(m *checkModel) {
			m.URL, m.Resolvers, m.DNSSEC = str("https://a.example.com/"), strSet("google", "quad9"), b(true)
		}, []string{"dnssec is for dns", "resolvers is for dns"}},
		{"graphql ok", func(m *checkModel) { gql(m, "{ viewer { id } }") }, nil},
		{"graphql needs url and query", func(m *checkModel) { m.Type = str("graphql") },
			[]string{"needs url", "needs query"}},
		{"graphql blank query", func(m *checkModel) { gql(m, "  \n") }, []string{"needs query"}},
		{"graphql subscription", func(m *checkModel) { gql(m, "subscription { x }") }, []string{"subscriptions are not checked"}},
		{"graphql mutation", func(m *checkModel) { gql(m, "mutation { x }") }, []string{"this is a mutation"}},
		{"graphql mutation allowed", func(m *checkModel) { gql(m, "mutation { x }"); m.AllowMutation = b(true) }, nil},
		{"graphql mutation, allow unknown", func(m *checkModel) { gql(m, "mutation { x }"); m.AllowMutation = types.BoolUnknown() }, nil},
		{"graphql several", func(m *checkModel) { gql(m, "query A { a } query B { b }") }, []string{"several operations"}},
		{"graphql several, named", func(m *checkModel) {
			gql(m, "query A { a } mutation B { b }")
			m.OperationName = str("A")
		}, nil},
		{"graphql named mutation of several", func(m *checkModel) {
			gql(m, "query A { a } mutation B { b }")
			m.OperationName = str("B")
		}, []string{"this is a mutation"}},
		{"graphql no such operation", func(m *checkModel) { gql(m, "query A { a }"); m.OperationName = str("B") },
			[]string{"no operation named B"}},
		{"graphql bad operation_name", func(m *checkModel) { gql(m, "query A { a }"); m.OperationName = str(" A") },
			[]string{"operation_name is a GraphQL name"}},
		{"graphql no operation", func(m *checkModel) { gql(m, "fragment F on T { a }") }, []string{"no operation"}},
		{"graphql commented mutation", func(m *checkModel) { gql(m, "# mutation { x }\n{ a }") }, nil},
		{"graphql tokens in query", func(m *checkModel) { gql(m, `{ a(k: "{{secret.X}}") }`) }, []string{"query is plain GraphQL"}},
		{"graphql query size", func(m *checkModel) { gql(m, "{ a }"+strings.Repeat(" # x\n", 2000)) }, []string{"at most 8 KB"}},
		{"graphql variables", func(m *checkModel) {
			gql(m, "{ a }")
			m.Variables = jsonOf(jsonObject, `{"a":"{{$uuid}}","b":"`+strings.Repeat("x", 4100)+`"}`)
		}, []string{"at most 4 KB", "plain values"}},
		{"graphql header assertion", func(m *checkModel) {
			gql(m, "{ a }")
			m.Assert = jsonOf(jsonAsserts, `[{"source":"header","op":"exists","header":"X"}]`)
		}, []string{"JSON path"}},
		{"graphql content-type", func(m *checkModel) {
			gql(m, "{ a }")
			m.Headers = types.MapValueMust(types.StringType, map[string]attr.Value{"content-type ": str("x")})
		}, []string{"Content-Type is set for you"}},
		{"graphql auth checked", func(m *checkModel) {
			gql(m, "{ a }")
			m.Auth = nullAuth()
			m.Auth.Kind = str("basic")
		}, []string{"auth.secret is required", "auth.username is required"}},
		{"graphql probe fields", func(m *checkModel) {
			gql(m, "{ a }")
			m.Method, m.Keyword, m.Follow = str("POST"), str("ok"), b(true)
		}, []string{"method is not used", "keyword is not used", "follow is not used"}},
		{"graphql fields on http", func(m *checkModel) {
			m.URL, m.Query, m.AllowMutation = str("https://a.example.com/"), str("{ a }"), b(true)
			m.Assert = jsonOf(jsonAsserts, `[]`)
		}, []string{"allow_mutation is for graphql", "assert is for graphql", "query is for graphql"}},
		{"graphql unknown query skips", func(m *checkModel) {
			m.Type, m.URL, m.Query = str("graphql"), str("https://api.acme.com/graphql"), types.StringUnknown()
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

func TestV06PlanModifiers(t *testing.T) {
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

	// typeBoolPlan
	for _, c := range []struct {
		set  map[string]tftypes.Value
		typ  string
		want types.Bool
	}{
		{map[string]tftypes.Value{"type": str("dns")}, "dns", types.BoolValue(false)},
		{map[string]tftypes.Value{}, "dns", types.BoolNull()}, // http
		{map[string]tftypes.Value{"type": str("graphql")}, "graphql", types.BoolValue(false)},
		{map[string]tftypes.Value{"type": str("graphql")}, "dns", types.BoolNull()},
		{map[string]tftypes.Value{"type": unkStr}, "dns", types.BoolUnknown()},
	} {
		c1, p1 := cfg(c.set)
		req := planmodifier.BoolRequest{Config: c1, Plan: p1, ConfigValue: types.BoolNull(), PlanValue: types.BoolUnknown()}
		resp := &planmodifier.BoolResponse{PlanValue: req.PlanValue}
		typeBoolPlan{c.typ}.PlanModifyBool(ctx, req, resp)
		if resp.Diagnostics.HasError() || !resp.PlanValue.Equal(c.want) {
			t.Errorf("typeBoolPlan %s %v: got %s want %s %v", c.typ, c.set, resp.PlanValue, c.want, resp.Diagnostics)
		}
	}
	// a configured value is left alone
	c1, p1 := cfg(map[string]tftypes.Value{"type": str("dns"), "dnssec": boolV(true)})
	breq := planmodifier.BoolRequest{Config: c1, Plan: p1, ConfigValue: types.BoolValue(true), PlanValue: types.BoolValue(true)}
	bresp := &planmodifier.BoolResponse{PlanValue: breq.PlanValue}
	typeBoolPlan{"dns"}.PlanModifyBool(ctx, breq, bresp)
	if !bresp.PlanValue.ValueBool() {
		t.Fatal("a configured value stays")
	}

	// sigWarnPlan: 7 with dnssec, null without, also over a stored 14 (removal goes back to 7)
	for _, c := range []struct {
		set  map[string]tftypes.Value
		want types.Int64
	}{
		{map[string]tftypes.Value{"type": str("dns"), "dnssec": boolV(true)}, types.Int64Value(7)},
		{map[string]tftypes.Value{"type": str("dns"), "dnssec": boolV(false)}, types.Int64Null()},
		{map[string]tftypes.Value{"type": str("dns")}, types.Int64Null()},
		{map[string]tftypes.Value{"type": str("dns"), "dnssec": unkBool}, types.Int64Unknown()},
	} {
		c1, p1 := cfg(c.set)
		req := planmodifier.Int64Request{Config: c1, Plan: p1, ConfigValue: types.Int64Null(), PlanValue: types.Int64Value(14),
			Path: path.Root("sig_warn_days")}
		resp := &planmodifier.Int64Response{PlanValue: req.PlanValue}
		sigWarnPlan{}.PlanModifyInt64(ctx, req, resp)
		if resp.Diagnostics.HasError() || !resp.PlanValue.Equal(c.want) {
			t.Errorf("sigWarnPlan %v: got %s want %s %v", c.set, resp.PlanValue, c.want, resp.Diagnostics)
		}
	}

	// operationPlan
	for _, c := range []struct {
		set  map[string]tftypes.Value
		want types.String
	}{
		{map[string]tftypes.Value{"type": str("graphql"), "query": str("{ a }")}, types.StringValue("query")},
		{map[string]tftypes.Value{"type": str("graphql"), "query": str("query A { a } mutation B { b }"),
			"operation_name": str("B")}, types.StringValue("mutation")},
		{map[string]tftypes.Value{"type": str("graphql"), "query": unkStr}, types.StringUnknown()},
		{map[string]tftypes.Value{"type": str("graphql"), "query": str("query A { a } query B { b }")}, types.StringUnknown()},
		{map[string]tftypes.Value{"type": str("dns")}, types.StringNull()},
		{map[string]tftypes.Value{}, types.StringNull()},
	} {
		c1, p1 := cfg(c.set)
		req := planmodifier.StringRequest{Config: c1, Plan: p1, ConfigValue: types.StringNull(), PlanValue: types.StringUnknown()}
		resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}
		operationPlan{}.PlanModifyString(ctx, req, resp)
		if resp.Diagnostics.HasError() || !resp.PlanValue.Equal(c.want) {
			t.Errorf("operationPlan %v: got %s want %s %v", c.set, resp.PlanValue, c.want, resp.Diagnostics)
		}
	}
}
