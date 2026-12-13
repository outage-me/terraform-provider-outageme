package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// What a user writes with jsonencode() and what the API stores for it (model._step adds
// the defaults, host, secret_refs and auth.token_host; jsonencode sorts keys).
const userSteps = `[{"name":"login","url":"https://api.acme.com/login","method":"post",
  "headers":{"Authorization":"Bearer {{secret.TOKEN}}"},"body":"{}",
  "expect":[201,200,200],"assert":[{"op":"eq","path":"$.ok","value":true},{"op":"exists","path":"$.id","value":1}],
  "extract":[{"name":"sid","path":"$.id"}],
  "auth":{"kind":"hmac","secret":"SIGNING","algo":"SHA256"}},
 {"url":"https://api.acme.com/me/{{sid}}","schema":"{\"type\":\"object\"}"}]`

const storedSteps = `[{"name":"login","method":"POST","url":"https://api.acme.com/login",
  "headers":{"Authorization":"Bearer {{secret.TOKEN}}"},"body":"{}","expect":[200,201],"max_ms":0,"follow":false,
  "host":"api.acme.com","auth":{"kind":"hmac","secret":"SIGNING","header":"X-Signature","algo":"sha256",
  "encoding":"hex","template":"{timestamp}.{body}","prefix":"","timestamp_header":""},
  "assert":[{"source":"json","op":"eq","path":"$.ok","value":true},{"source":"json","op":"exists","path":"$.id"}],
  "extract":[{"name":"sid","from":"json","path":"$.id"}],"secret_refs":["SIGNING","TOKEN"]},
 {"method":"GET","url":"https://api.acme.com/me/{{sid}}","headers":{},"body":"","expect":[],"max_ms":0,
  "follow":false,"host":"api.acme.com","schema":{"type":"object"}}]`

func TestStepsCompareByMeaning(t *testing.T) {
	a, err := canonicalSteps(userSteps)
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonicalSteps(storedSteps)
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("the stored copy should equal the config:\n%s\n%s", a, b)
	}
	ctx := context.Background()
	cfg := stepsValue{StringValue: types.StringValue(userSteps)}
	var stored []any
	_ = json.Unmarshal([]byte(storedSteps), &stored)
	read := stepsValue{StringValue: types.StringValue(canonicalJSON(stored))}
	if eq, _ := cfg.StringSemanticEquals(ctx, read); !eq {
		t.Fatal("read-back steps must be semantically equal to the config")
	}
	changed := stepsValue{StringValue: types.StringValue(strings.Replace(userSteps, "/login", "/signin", 1))}
	if eq, _ := cfg.StringSemanticEquals(ctx, changed); eq {
		t.Fatal("a different URL is a real change")
	}
	if eq, _ := cfg.StringSemanticEquals(ctx, stepsNull()); eq {
		t.Fatal("null is never equal")
	}
	// canonical output is stable
	if again, _ := canonicalSteps(a); again != a {
		t.Fatalf("canonical form not idempotent: %s", again)
	}
}

func TestParseStepsShape(t *testing.T) {
	eleven := "[" + strings.TrimSuffix(strings.Repeat(`{"url":"https://a.example.com/"},`, 11), ",") + "]"
	for _, bad := range []string{`not json`, `{"url":"x"}`, `[]`, `[1]`, eleven} {
		if _, err := parseSteps(bad); err == nil {
			t.Errorf("want an error for %s", bad)
		}
	}
	if _, err := parseSteps(`[{"url":"https://a.example.com/"}]`); err != nil {
		t.Fatal(err)
	}
}

func TestAuthReadBackKeepsTheConfig(t *testing.T) {
	api := map[string]any{"kind": "hmac", "secret": "SIGNING", "header": "X-Signature", "algo": "sha256",
		"encoding": "hex", "template": "{timestamp}.{body}", "prefix": "", "timestamp_header": ""}
	prior := &authModel{Kind: types.StringValue("hmac"), Secret: types.StringValue("SIGNING"),
		Algo: types.StringValue("SHA256")}
	for _, f := range []*types.String{&prior.Header, &prior.Username, &prior.TokenURL, &prior.ClientID, &prior.Scope,
		&prior.Audience, &prior.ClientAuth, &prior.Encoding, &prior.Template, &prior.Prefix, &prior.TimestampHeader} {
		*f = types.StringNull()
	}
	got := authFromAPI(api, prior)
	if *got != *prior {
		t.Fatalf("defaults and re-casing must not show as a diff: %+v", got)
	}
	// drift made in the app shows
	api["encoding"] = "base64"
	if got := authFromAPI(api, prior); got.Encoding.ValueString() != "base64" {
		t.Fatalf("want the drift, got %+v", got.Encoding)
	}
	// import: no prior, defaults dropped, token_host never mapped
	o := authFromAPI(map[string]any{"kind": "oauth2", "secret": "CS", "token_url": "https://id.acme.com/token",
		"token_host": "id.acme.com", "client_id": "abc", "scope": "", "audience": "", "client_auth": "post"}, nil)
	if o.ClientAuth.IsNull() != true || o.Scope.IsNull() != true || o.TokenURL.ValueString() == "" {
		t.Fatalf("import mapping: %+v", o)
	}
	if authFromAPI(nil, prior) != nil || authFromAPI(map[string]any{}, nil) != nil {
		t.Fatal("no auth reads back as no block")
	}
}

func nullAuth() *authModel {
	a := &authModel{}
	for _, f := range a.fields() {
		*f = types.StringNull()
	}
	return a
}

func TestAuthProblems(t *testing.T) {
	a := nullAuth()
	a.Kind, a.Secret, a.Username = types.StringValue("bearer"), types.StringValue("T"), types.StringValue("u")
	if p := authProblems(a); len(p) != 1 || !strings.Contains(p[0], "username") {
		t.Fatalf("bearer takes no username: %v", p)
	}
	a = nullAuth()
	a.Kind = types.StringValue("oauth2")
	if p := authProblems(a); len(p) != 3 {
		t.Fatalf("oauth2 needs secret, token_url, client_id: %v", p)
	}
	a = nullAuth()
	a.Kind, a.Secret, a.Header = types.StringValue("header"), types.StringValue("K"), types.StringValue("X-Key")
	if p := authProblems(a); len(p) != 0 {
		t.Fatalf("valid header auth: %v", p)
	}
	a.Kind = types.StringValue("digest")
	if p := authProblems(a); len(p) != 1 {
		t.Fatalf("unknown kind: %v", p)
	}
}

func emptyCheck() checkModel {
	return checkModel{Type: types.StringNull(), URL: types.StringNull(), Method: types.StringNull(),
		Headers: types.MapNull(types.StringType), Body: types.StringNull(), Expect: types.ListNull(types.Int64Type),
		Keyword: types.StringNull(), KeywordAbsent: types.BoolNull(), MaxMs: types.Int64Null(), Follow: types.BoolNull(),
		Host: types.StringNull(), Port: types.Int64Null(), Banner: types.StringNull(), Record: types.StringNull(),
		Answer: types.StringNull(), Interval: types.Int64Null(), Timeout: types.Int64Null(),
		Locations: types.ListNull(types.StringType), Period: types.Int64Null(), Cron: types.StringNull(),
		TZ: types.StringNull(), Grace: types.Int64Null(), MaxRun: types.Int64Null(), Rotation: types.StringNull(),
		PingURL: types.StringNull(), Steps: stepsNull(), MaxTotalMs: types.Int64Null()}
}

func TestConfigProblemsByType(t *testing.T) {
	cases := []struct {
		name string
		edit func(*checkModel)
		want []string
	}{
		{"http ok", func(m *checkModel) { m.URL = types.StringValue("https://a.example.com/") }, nil},
		{"http with heartbeat fields", func(m *checkModel) {
			m.URL, m.Period, m.Rotation = types.StringValue("https://a.example.com/"), types.Int64Value(60), types.StringValue("1")
		}, []string{"period is for heartbeat", "rotation is for heartbeat"}},
		{"heartbeat ok", func(m *checkModel) {
			m.Type, m.Cron, m.TZ = types.StringValue("heartbeat"), types.StringValue("@daily"), types.StringValue("Europe/Berlin")
		}, nil},
		{"heartbeat both", func(m *checkModel) {
			m.Type, m.Cron, m.Period = types.StringValue("heartbeat"), types.StringValue("@daily"), types.Int64Value(60)
		}, []string{"exactly one"}},
		{"heartbeat neither, tz, url", func(m *checkModel) {
			m.Type, m.TZ, m.URL = types.StringValue("heartbeat"), types.StringValue("UTC"), types.StringValue("https://a/")
		}, []string{"url is not used", "exactly one", "tz only"}},
		{"api needs steps, no url", func(m *checkModel) {
			m.Type, m.URL = types.StringValue("api"), types.StringValue("https://a/")
		}, []string{"url is not used", "needs steps"}},
		{"api auth is per step", func(m *checkModel) {
			m.Type, m.Steps = types.StringValue("api"), stepsValue{StringValue: types.StringValue(`[{"url":"https://a/"}]`)}
			m.Auth = nullAuth()
		}, []string{"auth is for http"}},
		{"unknown type skips", func(m *checkModel) { m.Type, m.Period = types.StringUnknown(), types.Int64Value(1) }, nil},
	}
	for _, c := range cases {
		m := emptyCheck()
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

func TestHeartbeatBodyAndReadBackConverge(t *testing.T) {
	ctx := context.Background()
	r := &checkResource{}
	m := emptyCheck()
	m.Type, m.Name, m.Cron = types.StringValue("heartbeat"), types.StringValue("nightly"), types.StringValue("@daily")
	m.Grace, m.Rotation = types.Int64Value(600), types.StringValue("2026-12")
	m.PingURL = types.StringValue("https://outage.me/hb/tok")
	var d diag.Diagnostics
	b := r.body(ctx, &m, &diagHolder{&d})
	if d.HasError() || b["type"] != "heartbeat" || b["cron"] != "@daily" || b["grace"] != int64(600) {
		t.Fatalf("body %v %v", b, d)
	}
	for _, k := range []string{"rotation", "ping_url", "steps", "auth", "url", "period"} {
		if _, ok := b[k]; ok {
			t.Fatalf("%s must not be sent: %v", k, b)
		}
	}
	// what the API stores and echoes (model._validate_heartbeat)
	echo := map[string]any{"check_id": "abcdef012345", "type": "heartbeat", "name": "nightly", "interval": 1.0,
		"locations": []any{}, "host": "", "tags": []any{}, "deps": []any{}, "paused": false, "verified": true,
		"schedule": "cron", "cron": "0 0 * * *", "tz": "UTC", "grace": 600.0, "max_run": 0.0, "alert_after": 1.0}
	r.fill(&m, echo)
	if m.Cron.ValueString() != "@daily" || m.TZ.ValueString() != "UTC" || m.Grace.ValueInt64() != 600 ||
		m.MaxRun.ValueInt64() != 0 || !m.Period.IsNull() || !m.Steps.IsNull() || m.Auth != nil {
		t.Fatalf("fill %+v", m)
	}
	if m.PingURL.ValueString() != "https://outage.me/hb/tok" || m.Rotation.ValueString() != "2026-12" {
		t.Fatal("ping_url and rotation live in state only")
	}
	if !m.Locations.IsNull() || !m.Host.IsNull() || !m.URL.IsNull() {
		t.Fatalf("a heartbeat has no probe fields: %+v", m)
	}
	// a cron really changed in the app shows as a diff
	echo["cron"] = "0 3 * * *"
	r.fill(&m, echo)
	if m.Cron.ValueString() != "0 3 * * *" {
		t.Fatalf("want drift, got %s", m.Cron)
	}
}

func TestApiCheckBodyAndReadBack(t *testing.T) {
	ctx := context.Background()
	r := &checkResource{}
	m := emptyCheck()
	m.Type, m.Steps = types.StringValue("api"), stepsValue{StringValue: types.StringValue(userSteps)}
	var d diag.Diagnostics
	b := r.body(ctx, &m, &diagHolder{&d})
	if steps, ok := b["steps"].([]any); d.HasError() || !ok || len(steps) != 2 {
		t.Fatalf("steps go as a JSON list: %v %v", b["steps"], d)
	}
	var stored []any
	_ = json.Unmarshal([]byte(storedSteps), &stored)
	r.fill(&m, map[string]any{"check_id": "abcdef012345", "type": "api", "steps": stored, "max_total_ms": 0.0,
		"host": "api.acme.com", "port": 443.0})
	if eq, _ := (stepsValue{StringValue: types.StringValue(userSteps)}).StringSemanticEquals(ctx, m.Steps); !eq {
		t.Fatalf("read-back steps differ: %s", m.Steps.ValueString())
	}
	if m.MaxTotalMs.ValueInt64() != 0 || m.Host.ValueString() != "api.acme.com" {
		t.Fatalf("%+v", m)
	}
	m.Steps = stepsValue{StringValue: types.StringValue(`{"url":1}`)}
	d = nil
	r.body(ctx, &m, &diagHolder{&d})
	if !d.HasError() {
		t.Fatal("bad steps JSON is a diagnostic")
	}
}

func TestNormCronAndRotates(t *testing.T) {
	if normCron(" @Daily ") != "0 0 * * *" || normCron("0  3 *\t* 1") != "0 3 * * 1" {
		t.Fatal("normCron")
	}
	n, v := types.StringNull(), types.StringValue
	if rotates(v("a"), v("a")) || rotates(v("a"), n) || !rotates(n, v("a")) || !rotates(v("a"), v("b")) ||
		!rotates(v("a"), types.StringUnknown()) {
		t.Fatal("rotates")
	}
}

type apiCall struct{ Method, Path, Body string }

func fakeAPI(t *testing.T, handle func(c apiCall) (int, string)) (*Client, *[]apiCall) {
	calls := &[]apiCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c := apiCall{r.Method, r.URL.EscapedPath(), string(b)}
		*calls = append(*calls, c)
		code, out := handle(c)
		w.WriteHeader(code)
		w.Write([]byte(out))
	}))
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, APIKey: "k"}, calls
}

func TestCreateHeartbeatGetsItsURL(t *testing.T) {
	ctx := context.Background()
	// today's API answers a create with rule fields without the URL: the provider rotates
	c, calls := fakeAPI(t, func(c apiCall) (int, string) {
		if c.Path == "/v1/monitor/checks/abcdef012345/rotate" {
			return 200, `{"check":{"check_id":"abcdef012345","type":"heartbeat"},"ping_url":"https://outage.me/hb/new"}`
		}
		return 201, `{"check":{"check_id":"abcdef012345","type":"heartbeat"}}`
	})
	chk, u, err := createCheck(ctx, c, map[string]any{"type": "heartbeat", "period": 60})
	if err != nil || u != "https://outage.me/hb/new" || chk["check_id"] != "abcdef012345" || len(*calls) != 2 {
		t.Fatalf("%v %v %v %v", chk, u, err, *calls)
	}
	// fixed API: the URL comes with the create, no rotate
	c, calls = fakeAPI(t, func(apiCall) (int, string) {
		return 201, `{"check":{"check_id":"abcdef012345","type":"heartbeat"},"ping_url":"https://outage.me/hb/first"}`
	})
	if _, u, err := createCheck(ctx, c, map[string]any{}); err != nil || u != "https://outage.me/hb/first" || len(*calls) != 1 {
		t.Fatalf("%v %v %v", u, err, *calls)
	}
	// http checks have no URL to fetch
	c, calls = fakeAPI(t, func(apiCall) (int, string) { return 201, `{"check":{"check_id":"x","type":"http"}}` })
	if _, u, err := createCheck(ctx, c, map[string]any{}); err != nil || u != "" || len(*calls) != 1 {
		t.Fatalf("%v %v %v", u, err, *calls)
	}
	// a failed fallback still returns the check, so the caller can save (and taint) it
	c, _ = fakeAPI(t, func(c apiCall) (int, string) {
		if strings.HasSuffix(c.Path, "/rotate") {
			return 403, `{"error":"Only an admin can do that."}`
		}
		return 201, `{"check":{"check_id":"abcdef012345","type":"heartbeat"}}`
	})
	if chk, _, err := createCheck(ctx, c, map[string]any{}); chk == nil || err == nil || !strings.Contains(err.Error(), "admin") {
		t.Fatalf("%v %v", chk, err)
	}
}

func TestSecretCalls(t *testing.T) {
	ctx := context.Background()
	c, calls := fakeAPI(t, func(c apiCall) (int, string) {
		switch {
		case c.Method == "GET":
			return 200, `{"secrets":[{"name":"API_TOKEN","updated_at":1}]}`
		case c.Method == "DELETE" && c.Path == "/v1/monitor/secrets/USED":
			return 409, `{"error":"Used by Shop. Change those checks first."}`
		case c.Method == "DELETE" && c.Path == "/v1/monitor/secrets/GONE":
			return 404, `{"error":"No such secret."}`
		}
		return 200, `{"secret":{"name":"API_TOKEN"}}`
	})
	if err := putSecret(ctx, c, "API_TOKEN", "s3cr3t-value"); err != nil {
		t.Fatal(err)
	}
	if got := (*calls)[0]; got.Method != "PUT" || got.Path != "/v1/monitor/secrets/API_TOKEN" || got.Body != `{"value":"s3cr3t-value"}` {
		t.Fatalf("%+v", got)
	}
	if ok, err := secretExists(ctx, c, "API_TOKEN"); !ok || err != nil {
		t.Fatal("listed secret")
	}
	if ok, _ := secretExists(ctx, c, "OTHER"); ok {
		t.Fatal("unlisted secret")
	}
	err := deleteSecret(ctx, c, "USED")
	if !errors.Is(err, errSecretInUse) || !strings.Contains(err.Error(), "Used by Shop") {
		t.Fatalf("409: %v", err)
	}
	if err := deleteSecret(ctx, c, "GONE"); err != nil {
		t.Fatalf("an already-deleted secret is fine: %v", err)
	}
}

func TestSchemasAreValid(t *testing.T) {
	ctx := context.Background()
	for _, f := range []func() resource.Resource{NewCheckResource, NewSecretResource, NewChannelResource,
		NewWindowResource, NewDomainResource, NewVerificationResource, NewPageResource} {
		var resp resource.SchemaResponse
		f().Schema(ctx, resource.SchemaRequest{}, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		if d := resp.Schema.ValidateImplementation(ctx); d.HasError() {
			t.Fatal(d)
		}
	}
}
