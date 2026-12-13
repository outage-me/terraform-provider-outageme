package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func NewCheckResource() resource.Resource { return &checkResource{} }

var (
	_ resource.ResourceWithValidateConfig = &checkResource{}
	_ resource.ResourceWithImportState    = &checkResource{}
)

type checkResource struct{ c *Client }

type checkModel struct {
	ID            types.String  `tfsdk:"id"`
	Type          types.String  `tfsdk:"type"`
	Name          types.String  `tfsdk:"name"`
	URL           types.String  `tfsdk:"url"`
	Method        types.String  `tfsdk:"method"`
	Headers       types.Map     `tfsdk:"headers"`
	Body          types.String  `tfsdk:"body"`
	Expect        types.List    `tfsdk:"expect"`
	Keyword       types.String  `tfsdk:"keyword"`
	KeywordAbsent types.Bool    `tfsdk:"keyword_absent"`
	MaxMs         types.Int64   `tfsdk:"max_ms"`
	Follow        types.Bool    `tfsdk:"follow"`
	Host          types.String  `tfsdk:"host"`
	Port          types.Int64   `tfsdk:"port"`
	Banner        types.String  `tfsdk:"banner"`
	Record        types.String  `tfsdk:"record"`
	Answer        types.String  `tfsdk:"answer"`
	Interval      types.Int64   `tfsdk:"interval"`
	Timeout       types.Int64   `tfsdk:"timeout"`
	Locations     types.List    `tfsdk:"locations"`
	Tags          types.List    `tfsdk:"tags"`
	Deps          types.List    `tfsdk:"deps"`
	Paused        types.Bool    `tfsdk:"paused"`
	SLA           types.Float64 `tfsdk:"sla"`
	AlertAfter    types.Int64   `tfsdk:"alert_after"`
	RealertMin    types.Int64   `tfsdk:"realert_min"`
	EscalateMin   types.Int64   `tfsdk:"escalate_min"`
	Channels      types.List    `tfsdk:"channels"`
	EscalateTo    types.List    `tfsdk:"escalate_to"`
	Verified      types.Bool    `tfsdk:"verified"`
	// heartbeat (#296)
	Period   types.Int64  `tfsdk:"period"`
	Cron     types.String `tfsdk:"cron"`
	TZ       types.String `tfsdk:"tz"`
	Grace    types.Int64  `tfsdk:"grace"`
	MaxRun   types.Int64  `tfsdk:"max_run"`
	PingURL  types.String `tfsdk:"ping_url"`
	Rotation types.String `tfsdk:"rotation"`
	// api (#302) and auth (#303)
	Steps      stepsValue  `tfsdk:"steps"`
	MaxTotalMs types.Int64 `tfsdk:"max_total_ms"`
	Auth       *authModel  `tfsdk:"auth"`
	// webhook (#304)
	Event              jsonValue     `tfsdk:"event"`
	Signing            *signingModel `tfsdk:"signing"`
	RejectBadSignature types.Bool    `tfsdk:"reject_bad_signature"`
	// mcp (#306)
	ExpectTools    types.List     `tfsdk:"expect_tools"`
	ExpectProtocol types.String   `tfsdk:"expect_protocol"`
	OAuthMetadata  types.Bool     `tfsdk:"oauth_metadata"`
	ToolCall       *toolCallModel `tfsdk:"tool_call"`
	// model (#306)
	ModelProvider types.String `tfsdk:"model_provider"`
	Model         types.String `tfsdk:"model"`
	Secret        types.String `tfsdk:"secret"`
	Stream        types.Bool   `tfsdk:"stream"`
	MaxTTFTMs     types.Int64  `tfsdk:"max_ttft_ms"`
	CallsPerMonth types.Int64  `tfsdk:"calls_per_month"`
	// dns modes (#298)
	Resolvers     types.Set   `tfsdk:"resolvers"`
	Authoritative types.Bool  `tfsdk:"authoritative"`
	DNSSEC        types.Bool  `tfsdk:"dnssec"`
	SigWarnDays   types.Int64 `tfsdk:"sig_warn_days"`
	// graphql (#305)
	Query         types.String `tfsdk:"query"`
	Variables     jsonValue    `tfsdk:"variables"`
	OperationName types.String `tfsdk:"operation_name"`
	AllowMutation types.Bool   `tfsdk:"allow_mutation"`
	Assert        jsonValue    `tfsdk:"assert"`
	Operation     types.String `tfsdk:"operation"`
	// grpc (#305)
	TLS          types.Bool   `tfsdk:"tls"`
	Service      types.String `tfsdk:"service"`
	CertWarnDays types.Int64  `tfsdk:"cert_warn_days"`
	// browser (#226/#227)
	Mode        types.String  `tfsdk:"mode"`
	Viewport    types.String  `tfsdk:"viewport"`
	Waterfall   types.Int64   `tfsdk:"waterfall"`
	AllowHosts  types.Set     `tfsdk:"allow_hosts"`
	MaxLCPMs    types.Int64   `tfsdk:"max_lcp_ms"`
	MaxLoadMs   types.Int64   `tfsdk:"max_load_ms"`
	MaxTTFBMs   types.Int64   `tfsdk:"max_ttfb_ms"`
	MaxBytes    types.Int64   `tfsdk:"max_bytes"`
	MaxRequests types.Int64   `tfsdk:"max_requests"`
	MaxCLS      types.Float64 `tfsdk:"max_cls"`
	TrendPct    types.Int64   `tfsdk:"trend_pct"`
	// read-only, where the API returns them
	Hosts      types.List `tfsdk:"hosts"`
	SecretRefs types.List `tfsdk:"secret_refs"`
}

func (r *checkResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_check"
}

func (r *checkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	str := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Description: desc}
	}
	strC := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Computed: true, Description: desc}
	}
	intC := func(desc string) schema.Int64Attribute {
		return schema.Int64Attribute{Optional: true, Computed: true, Description: desc}
	}
	boolC := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{Optional: true, Computed: true, Description: desc}
	}
	strList := func(desc string) schema.ListAttribute {
		return schema.ListAttribute{ElementType: types.StringType, Optional: true, Description: desc}
	}
	authStr := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Description: desc}
	}
	browserInt := func(desc string) schema.Int64Attribute {
		return schema.Int64Attribute{Optional: true, Computed: true, Description: desc,
			PlanModifiers: []planmodifier.Int64{typeInt64Plan{map[string]int64{"browser": 0}}}}
	}
	resp.Schema = schema.Schema{
		Description: "An uptime check on your own endpoint, run from 3-7 locations, a multi-step API check (type api), a GraphQL operation (type graphql), a gRPC health check (type grpc), a real-browser page-speed or scripted journey check (type browser), a signed test event to your webhook receiver (type webhook), an MCP server check (type mcp), an AI model API check (type model), or a heartbeat your own job calls (type heartbeat). Until its domain is verified (outageme_domain), a probed check is limited to a plain GET on port 80/443 every 5 minutes or slower.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"type": schema.StringAttribute{Optional: true, Computed: true,
				Description: "http (default), tcp, dns, api, graphql, grpc, browser, webhook, mcp, model or heartbeat. Changing to or from heartbeat replaces the check.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(heartbeatBoundary,
					"A heartbeat can't become a probed check or back.", "A heartbeat can't become a probed check or back.")}},
			"name":           strC("Display name; defaults from the target."),
			"url":            str("http, graphql, browser, webhook and mcp checks: the http(s) URL (browser: the page to load first); model checks with model_provider openai_compatible: the https chat completions endpoint."),
			"method":         strC("http checks: GET (default), HEAD, POST, PUT or OPTIONS."),
			"headers":        schema.MapAttribute{ElementType: types.StringType, Optional: true, Sensitive: true, Description: "http, graphql, grpc, webhook and mcp checks: request headers (verified domains only; webhook: plain values; graphql: no Content-Type; grpc: the call's metadata, names in lower case, no grpc-*, te, content-type or user-agent)."},
			"body":           str("http checks: request body for POST/PUT."),
			"expect":         schema.ListAttribute{ElementType: types.Int64Type, Optional: true, Description: "Accepted HTTP statuses; omitted = 200-399."},
			"keyword":        str("http checks: the page must contain this text."),
			"keyword_absent": boolC("Invert keyword: the page must NOT contain it."),
			"max_ms":         intC("Fail when slower than this many milliseconds (0 = off, at most 30000)."),
			"follow":         boolC("Follow redirects."),
			"host":           strC("tcp, dns and grpc checks: the host name, in lower case (http, browser: derived from url)."),
			"port": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{grpcTLSPlan{tls: 443, plain: 80}},
				Description: "tcp and grpc checks: the port (grpc: default 443, or 80 with tls = false; http, browser: derived from url)."},
			"banner":   str("tcp checks: the greeting must contain this text."),
			"record":   strC("dns checks: A, AAAA, CNAME, MX, TXT or NS."),
			"answer":   str("dns checks: the expected answer."),
			"interval": intC("Minutes between checks: 1, 5 (default) or 15. webhook: 15 only. mcp on an unverified domain: 15. model: 5 or 15 (default). browser: 15 (default), 30 or 60."),
			"timeout":  intC("Seconds, 1-30 (default 10; browser: per action, default 15)."),
			"locations": schema.ListAttribute{ElementType: types.StringType, Optional: true, Computed: true,
				Description: "At least 3 of us-east-1, eu-west-2, eu-central-1, ap-south-1, ap-southeast-1, plus sa-east-1 and us-west-2 on paid plans. browser checks: where the browser runs; v1 allows only us-east-1 (Virginia), which is also what leaving it out gives (the API decides, so new browser regions need no provider release)."},
			"tags":         strList("Short labels, for maintenance windows and filters."),
			"deps":         strList("outage.me provider names this endpoint depends on (shown on incidents)."),
			"paused":       boolC("Pause the check (closes an open incident quietly)."),
			"sla":          schema.Float64Attribute{Optional: true, Description: "SLA target %, 90-99.999."},
			"alert_after":  intC("Alert after this many confirmed-down minutes (default 1)."),
			"realert_min":  intC("Repeat the alert every N minutes while down (0 = never)."),
			"escalate_min": intC("Escalate if unacknowledged after N minutes (0 = never)."),
			"channels":     strList("outageme_channel ids to alert."),
			"escalate_to":  strList("outageme_channel ids to escalate to."),
			"verified":     schema.BoolAttribute{Computed: true, Description: "Whether a verified domain covers the host."},
			"period":       schema.Int64Attribute{Optional: true, Description: "heartbeat: seconds between check-ins, 60 to 2678400 (31 days). Or cron."},
			"cron":         str("heartbeat: a 5-field cron expression (or @daily, @hourly…) instead of period."),
			"tz":           strC("heartbeat: IANA time zone for cron (default UTC)."),
			"grace":        intC("heartbeat: seconds late before it is down, 60 to 604800 (default 300)."),
			"max_run":      intC("heartbeat: seconds from /start to success before it is down (0 = off, default)."),
			"ping_url": schema.StringAttribute{Computed: true, Sensitive: true,
				PlanModifiers: []planmodifier.String{pingURLPlan{}},
				Description:   "heartbeat: the check-in URL your job calls (GET/POST/HEAD; /start and /fail suffixes). The API returns it only at creation and on rotation, so it lives in state only; an imported heartbeat has none until you set rotation."},
			"rotation": str("heartbeat: the \"new URL\" action. Set or change this to any new value (a date, a counter) and apply: the check gets a new ping_url and the old one stops working at once. Removing it does nothing."),
			"steps": schema.StringAttribute{Optional: true, CustomType: stepsType{},
				Description: "api and browser checks (Team plan; every host on a verified domain): the steps as JSON, written with jsonencode([...]). api: 1 to 10 objects with url and optionally name, method, headers, body, expect, max_ms, follow, auth, schema, assert, extract. browser (mode transaction): 1 to 25 objects with action (goto, click, fill, press, wait_for, expect_text, expect_url, expect_visible) and the fields it takes: selector, url, value, key, state, ms, text, contains, plus name and timeout. Compared by meaning: key order, whitespace and the defaults the API fills in never show as a diff."},
			"max_total_ms": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{typeInt64Plan{map[string]int64{"api": 0, "browser": 0}}},
				Description: "api and browser checks: limit for all steps together in milliseconds (0 = off; api: max 40000, browser: max 60000)."},
			"event": schema.StringAttribute{Optional: true, CustomType: jsonType{kind: jsonObject},
				Description: "webhook checks: the test event as a JSON object, written with jsonencode({...}), at most 8 KB; omitted = {\"type\":\"outage_me.test\"}. \"outage_me_test\": true is added and the X-OutageMe-Test: 1 header is sent. String values may use {{$timestamp}}, {{$uuid}} and {{$random}}; never a secret. Compared by meaning."},
			"reject_bad_signature": boolC("webhook checks: also send the event with a wrong signature; the check fails if the receiver accepts it (2xx). Needs a signing scheme."),
			"expect_tools":         strList("mcp checks: tool names tools/list must include (up to 50)."),
			"expect_protocol":      str("mcp checks: the exact protocol version the server must answer, e.g. 2025-06-18."),
			"oauth_metadata":       boolC("mcp checks (verified domains): check the RFC 9728 protected-resource metadata and its authorization server."),
			"model_provider":       str("model checks: openai, anthropic, gemini or openai_compatible (any /v1/chat/completions on a verified domain, given as url)."),
			"model":                str("model checks: the model id, e.g. gpt-4o-mini or claude-haiku-4-5."),
			"secret":               str("model checks: the outageme_secret name holding the provider API key (never the key)."),
			"stream":               boolC("model checks: stream and record the time to the first token (default true)."),
			"max_ttft_ms":          intC("model checks: fail when the first token is slower than this many milliseconds (0 = off)."),
			"calls_per_month": schema.Int64Attribute{Computed: true, PlanModifiers: []planmodifier.Int64{callsPerMonthPlan{}},
				Description: "model checks: the calls a month this check makes (interval x locations); each costs you tokens with your provider."},
			"resolvers": schema.SetAttribute{ElementType: types.StringType, Optional: true,
				Description: "dns checks: propagation; compare the record across at least 2 of cloudflare, google, quad9 and opendns, asked from each location. Any disagreement fails."},
			"authoritative": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{typeBoolPlan{"dns"}},
				Description: "dns checks: ask each of the zone's name servers directly; unreachable or non-authoritative fails, different answers fail, different SOA serials warn."},
			"dnssec": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{typeBoolPlan{"dns"}},
				Description: "dns checks: validate through Cloudflare and Google; bogus or unsigned fails, a signature near expiry warns."},
			"sig_warn_days": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{sigWarnPlan{}},
				Description: "dns checks with dnssec: warn this many days (1-30, default 7) before a signature expires."},
			"query": str("graphql checks: the GraphQL document, at most 8 KB, plain (values go in variables, secrets in headers or auth)."),
			"variables": schema.StringAttribute{Optional: true, CustomType: jsonType{kind: jsonObject},
				Description: "graphql checks: the variables as a JSON object, written with jsonencode({...}), at most 4 KB, no secrets. Compared by meaning."},
			"operation_name": str("graphql checks: the operation to run when query has several."),
			"allow_mutation": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{typeBoolPlan{"graphql"}},
				Description: "graphql checks: allow a mutation (it runs every interval, from every location)."},
			"assert": schema.StringAttribute{Optional: true, CustomType: jsonType{kind: jsonAsserts},
				Description: "graphql checks: assertions on the response's JSON paths, as in api steps: jsonencode([{ op, path, value }]) (source json only). Compared by meaning."},
			"operation": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{operationPlan{}},
				Description: "graphql checks: the operation that runs, query or mutation."},
			"tls": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{typeBoolDefaultPlan{"grpc", true}},
				Description: "grpc checks: TLS with ALPN h2 (default true); false is plaintext h2c with prior knowledge."},
			"service": str("grpc checks: the service name to ask the health service about, e.g. my.package.Orders; left out = the whole server."),
			"cert_warn_days": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{grpcTLSPlan{tls: defaultCertWarnDays, plain: 0, nullElsewhere: true}},
				Description: "grpc checks: warn this many days (0-365, default 30) before the certificate expires; 0 with tls = false."},
			"mode": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.String{typeStringPlan{"browser", "pagespeed"}},
				Description: "browser checks: pagespeed (default; load url and measure it) or transaction (load url, then run steps)."},
			"viewport": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.String{typeStringPlan{"browser", "desktop"}},
				Description: "browser checks: desktop (1366x900, default) or mobile (390x844)."},
			"waterfall": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{typeInt64Plan{map[string]int64{"browser": defaultWaterfall}}},
				Description: "browser checks: how many of the slowest requests the result keeps (1-20, default 10)."},
			"allow_hosts": schema.SetAttribute{ElementType: types.StringType, Optional: true,
				Description: "browser checks: up to 5 more hosts the page may navigate to (lower case), each on a verified domain or a known identity provider (Auth0, Okta, Cognito, Microsoft, Google)."},
			"max_lcp_ms":   browserInt("browser checks: fail when Largest Contentful Paint is over this many milliseconds (0 = off, at most 60000)."),
			"max_load_ms":  browserInt("browser checks: fail when the page load is over this many milliseconds (0 = off, at most 60000)."),
			"max_ttfb_ms":  browserInt("browser checks: fail when the time to first byte is over this many milliseconds (0 = off, at most 60000)."),
			"max_bytes":    browserInt("browser checks: fail when the page weighs more than this many bytes (0 = off, at most 209715200)."),
			"max_requests": browserInt("browser checks: fail when the page makes more requests than this (0 = off, at most 5000)."),
			"trend_pct":    browserInt("browser checks, mode pagespeed: fail when LCP (or load) is worse than its own 7-day median by more than this percentage (0 = off, else 10-500)."),
			"max_cls": schema.Float64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Float64{typeFloat64Plan{"browser", 0}},
				Description: "browser checks: fail when the cumulative layout shift is over this (0 = off, at most 10, up to 3 decimals)."},
			"hosts": schema.ListAttribute{ElementType: types.StringType, Computed: true,
				Description: "api and browser checks: every host the check visits, as the API worked it out."},
			"secret_refs": schema.ListAttribute{ElementType: types.StringType, Computed: true,
				Description: "The outageme_secret names the check uses ({{secret.NAME}} and auth), as the API worked them out."},
		},
		Blocks: map[string]schema.Block{
			"auth": schema.SingleNestedBlock{
				Description: "http, graphql and mcp checks (Team plan, verified domains): authenticate with an org secret (outageme_secret). Holds secret NAMES, never values. Header values and the body may also use {{secret.NAME}}.",
				Attributes: map[string]schema.Attribute{
					"kind":             authStr("Required: bearer, header, basic, oauth2 or hmac."),
					"secret":           authStr("Required: the outageme_secret name (token, password, client secret or signing key)."),
					"header":           authStr("header and hmac: the header to set (hmac default X-Signature)."),
					"username":         authStr("basic: the user name (may use {{secret.NAME}})."),
					"token_url":        authStr("oauth2: the https token endpoint (verified domain or a known identity provider)."),
					"client_id":        authStr("oauth2: the client ID (may use {{secret.NAME}})."),
					"scope":            authStr("oauth2: optional scope."),
					"audience":         authStr("oauth2: optional audience."),
					"client_auth":      authStr("oauth2: post (default) or basic."),
					"algo":             authStr("hmac: sha256 (default), sha1 or sha512."),
					"encoding":         authStr("hmac: hex (default) or base64."),
					"template":         authStr("hmac: the string to sign from {method} {path} {query} {body} {timestamp} {host} (default {timestamp}.{body})."),
					"prefix":           authStr("hmac: text before the signature, e.g. sha256=."),
					"timestamp_header": authStr("hmac: also send the timestamp in this header."),
				},
			},
			"signing": schema.SingleNestedBlock{
				Description: "webhook checks: sign the event the way your provider does, with the key in an org secret (outageme_secret). Holds the secret NAME, never the value. No block = unsigned.",
				Attributes: map[string]schema.Attribute{
					"scheme":           authStr("Required: stripe (Stripe-Signature), standard (Standard Webhooks: Svix, Clerk, Resend…), hmac (generic) or none."),
					"secret":           authStr("stripe, standard and hmac (required): the outageme_secret name of the signing key."),
					"header":           authStr("stripe (default Stripe-Signature) and hmac (default X-Signature): the signature header."),
					"algo":             authStr("hmac: sha256 (default), sha1 or sha512."),
					"encoding":         authStr("hmac: hex (default) or base64."),
					"template":         authStr("hmac: the string to sign from {body} (required), {timestamp} and {id} (default {body})."),
					"prefix":           authStr("hmac: text before the signature, e.g. sha256=."),
					"timestamp_header": authStr("hmac: send the timestamp in this header (required when template uses {timestamp})."),
				},
			},
			"tool_call": schema.SingleNestedBlock{
				Description: "mcp checks (verified domains): call one tool and assert on its result. Called only when the server annotates the tool readOnlyHint.",
				Attributes: map[string]schema.Attribute{
					"name": authStr("Required: the tool to call."),
					"arguments": schema.StringAttribute{Optional: true, CustomType: jsonType{kind: jsonObject},
						Description: "The arguments as a JSON object, written with jsonencode({...}), at most 4 KB, no secrets. Compared by meaning."},
					"assert": schema.StringAttribute{Optional: true, CustomType: jsonType{kind: jsonAsserts},
						Description: "Assertions on the result, as in api steps: jsonencode([{ source, op, path/header, value }]). Compared by meaning."},
				},
			},
		},
	}
}

// heartbeatBoundary: the API refuses to turn a heartbeat into a probed check or back.
func heartbeatBoundary(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	if req.StateValue.IsNull() || req.PlanValue.IsUnknown() || req.PlanValue.IsNull() {
		return
	}
	resp.RequiresReplace = (req.StateValue.ValueString() == "heartbeat") != (req.PlanValue.ValueString() == "heartbeat")
}

func (r *checkResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m checkModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for _, p := range configProblems(&m) {
		resp.Diagnostics.AddError("Invalid check configuration", p)
	}
}

func (r *checkResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.c = configureClient(req, resp)
}

func (r *checkResource) body(ctx context.Context, m *checkModel, resp *diagHolder) map[string]any {
	b := map[string]any{}
	for k, v := range map[string]types.String{"type": m.Type, "name": m.Name, "url": m.URL, "method": m.Method,
		"body": m.Body, "keyword": m.Keyword, "host": m.Host, "banner": m.Banner, "record": m.Record, "answer": m.Answer,
		"cron": m.Cron, "tz": m.TZ} {
		putStr(b, k, v)
	}
	for k, v := range map[string]types.Int64{"max_ms": m.MaxMs, "port": m.Port, "interval": m.Interval, "timeout": m.Timeout,
		"period": m.Period, "grace": m.Grace, "max_run": m.MaxRun, "max_total_ms": m.MaxTotalMs} {
		putInt(b, k, v)
	}
	if !m.Steps.IsNull() && !m.Steps.IsUnknown() {
		steps, err := parseSteps(m.Steps.ValueString())
		if err != nil {
			resp.d.AddAttributeError(path.Root("steps"), "Invalid steps", err.Error())
		} else {
			b["steps"] = steps
		}
	}
	if a := authBody(m.Auth); a != nil {
		b["auth"] = a
	}
	r.typedBody(ctx, m, b, resp)
	r.v06Body(ctx, m, b, resp)
	r.v07Body(ctx, m, b, resp)
	for k, v := range map[string]types.Bool{"keyword_absent": m.KeywordAbsent, "follow": m.Follow, "paused": m.Paused} {
		putBool(b, k, v)
	}
	putMap(ctx, b, "headers", m.Headers, resp.d)
	putList[int64](ctx, b, "expect", m.Expect, resp.d)
	putList[string](ctx, b, "locations", m.Locations, resp.d)
	putList[string](ctx, b, "tags", m.Tags, resp.d)
	putList[string](ctx, b, "deps", m.Deps, resp.d)
	// rule fields are always sent, so removing one from the config clears it
	b["sla"] = nil
	putFloat(b, "sla", m.SLA)
	for k, v := range map[string]types.Int64{"alert_after": m.AlertAfter, "realert_min": m.RealertMin, "escalate_min": m.EscalateMin} {
		putInt(b, k, v)
	}
	b["channels"], b["escalate_to"] = []string{}, []string{}
	putList[string](ctx, b, "channels", m.Channels, resp.d)
	putList[string](ctx, b, "escalate_to", m.EscalateTo, resp.d)
	return b
}

func withDefault(v types.Int64, d int64) types.Int64 {
	if v.IsNull() {
		return types.Int64Value(d)
	}
	return v
}

// fill maps an API check onto m, which holds the prior values (plan or state): the API
// can't return ping_url or rotation, so those are left alone.
func (r *checkResource) fill(m *checkModel, c map[string]any) {
	priorCron, priorAuth := m.Cron, m.Auth
	priorEvent, priorSigning, priorToolCall, priorExpect := m.Event, m.Signing, m.ToolCall, m.Expect
	priorQuery, priorVariables, priorAssert := m.Query, m.Variables, m.Assert
	priorService := m.Service
	m.ID = jStr(c, "check_id")
	m.Type, m.Name, m.URL = jStr(c, "type"), jStr(c, "name"), jStr(c, "url")
	m.Method, m.Body, m.Keyword = jStr(c, "method"), jStr(c, "body"), jStr(c, "keyword")
	m.Host, m.Banner, m.Record, m.Answer = jStr(c, "host"), jStr(c, "banner"), jStr(c, "record"), jStr(c, "answer")
	m.KeywordAbsent, m.Follow, m.Paused = jBool(c, "keyword_absent"), jBool(c, "follow"), jBool(c, "paused")
	m.MaxMs, m.Port, m.Interval, m.Timeout = withDefault(jInt(c, "max_ms"), 0), jInt(c, "port"), jInt(c, "interval"), jInt(c, "timeout")
	m.Headers, m.Expect = jStrMap(c, "headers"), jIntList(c, "expect")
	if sameStatuses(priorExpect, m.Expect) {
		m.Expect = priorExpect // the API sorts and de-duplicates: [204, 200] is stored as [200, 204]
	}
	m.Locations, m.Tags, m.Deps = jStrList(c, "locations"), jStrList(c, "tags"), jStrList(c, "deps")
	m.SLA = jFloat(c, "sla")
	m.AlertAfter = withDefault(jInt(c, "alert_after"), 1)
	m.RealertMin, m.EscalateMin = withDefault(jInt(c, "realert_min"), 0), withDefault(jInt(c, "escalate_min"), 0)
	m.Channels, m.EscalateTo = jStrList(c, "channels"), jStrList(c, "escalate_to")
	m.Verified = jBool(c, "verified")
	m.Period, m.TZ, m.Grace, m.MaxRun = jInt(c, "period"), jStr(c, "tz"), jInt(c, "grace"), jInt(c, "max_run")
	m.Cron = jStr(c, "cron")
	if !priorCron.IsNull() && !priorCron.IsUnknown() && normCron(priorCron.ValueString()) == m.Cron.ValueString() {
		m.Cron = priorCron // "@daily" is stored as "0 0 * * *"
	}
	m.MaxTotalMs = jInt(c, "max_total_ms")
	if fmt.Sprint(c["type"]) == "browser" {
		m.MaxTotalMs = withDefault(m.MaxTotalMs, 0) // stored only when set
	}
	m.Steps = stepsNull()
	if raw, ok := c["steps"].([]any); ok && len(raw) > 0 {
		m.Steps = stepsValue{StringValue: types.StringValue(canonicalJSON(raw))}
	}
	m.Auth = authFromAPI(c["auth"], priorAuth)
	// webhook
	m.Event = jsonNull(jsonObject)
	if ev, ok := c["event"].(map[string]any); ok {
		m.Event = jsonFromAPI(jsonObject, ev, priorEvent)
		if priorEvent.IsNull() && canonOf(jsonObject, ev) == defaultEvent {
			m.Event = jsonNull(jsonObject) // the default the API fills in
		}
	}
	m.Signing = signingFromAPI(c["signing"], priorSigning)
	m.RejectBadSignature = jBoolOpt(c, "reject_bad_signature")
	// mcp
	m.ExpectTools, m.ExpectProtocol = jStrList(c, "expect_tools"), jStr(c, "expect_protocol")
	m.OAuthMetadata = jBoolOpt(c, "oauth_metadata")
	m.ToolCall = toolCallFromAPI(c["tool_call"], priorToolCall)
	// model
	m.ModelProvider, m.Model, m.Secret = jStr(c, "provider"), jStr(c, "model"), jStr(c, "secret")
	m.Stream, m.MaxTTFTMs, m.CallsPerMonth = jBoolOpt(c, "stream"), jInt(c, "max_ttft_ms"), jInt(c, "calls_per_month")
	// dns modes
	m.Resolvers = resolversFromAPI(c)
	m.Authoritative, m.DNSSEC = typeBool(c, "authoritative", "dns"), typeBool(c, "dnssec", "dns")
	m.SigWarnDays = jInt(c, "sig_warn_days")
	// graphql
	m.Query = queryFromAPI(c, priorQuery)
	m.Variables = jsonNull(jsonObject)
	if fmt.Sprint(c["type"]) == "graphql" {
		m.Variables = jsonFromAPI(jsonObject, c["variables"], priorVariables)
	}
	m.Assert = jsonFromAPI(jsonAsserts, c["assert"], priorAssert)
	m.OperationName, m.Operation = jStr(c, "operation_name"), jStr(c, "operation")
	m.AllowMutation = typeBool(c, "allow_mutation", "graphql")
	fillV07(m, c, priorService)
}

// v06Body adds the dns mode and graphql fields to an API body.
func (r *checkResource) v06Body(ctx context.Context, m *checkModel, b map[string]any, resp *diagHolder) {
	putStr(b, "query", m.Query)
	putStr(b, "operation_name", m.OperationName)
	for k, v := range map[string]types.Bool{"authoritative": m.Authoritative, "dnssec": m.DNSSEC,
		"allow_mutation": m.AllowMutation} {
		putBool(b, k, v)
	}
	putInt(b, "sig_warn_days", m.SigWarnDays)
	if known(m.Resolvers) {
		var rs []string
		resp.d.Append(m.Resolvers.ElementsAs(ctx, &rs, false)...)
		b["resolvers"] = rs
	}
	for k, v := range map[string]jsonValue{"variables": m.Variables, "assert": m.Assert} {
		if !v.known() {
			continue
		}
		raw, err := parseKind(v.kind, v.ValueString())
		if err != nil {
			resp.d.AddAttributeError(path.Root(k), "Invalid "+k, err.Error())
			continue
		}
		b[k] = raw
	}
}

// typedBody adds the webhook, mcp and model fields to an API body.
func (r *checkResource) typedBody(ctx context.Context, m *checkModel, b map[string]any, resp *diagHolder) {
	for k, v := range map[string]types.String{"expect_protocol": m.ExpectProtocol, "provider": m.ModelProvider,
		"model": m.Model, "secret": m.Secret} {
		putStr(b, k, v)
	}
	for k, v := range map[string]types.Bool{"reject_bad_signature": m.RejectBadSignature,
		"oauth_metadata": m.OAuthMetadata, "stream": m.Stream} {
		putBool(b, k, v)
	}
	putInt(b, "max_ttft_ms", m.MaxTTFTMs)
	putList[string](ctx, b, "expect_tools", m.ExpectTools, resp.d)
	if m.Event.known() {
		ev, err := parseKind(jsonObject, m.Event.ValueString())
		if err != nil {
			resp.d.AddAttributeError(path.Root("event"), "Invalid event", err.Error())
		} else {
			b["event"] = ev
		}
	}
	if s := signingBody(m.Signing); s != nil {
		b["signing"] = s
	}
	if t := toolCallBody(m.ToolCall, resp); t != nil {
		b["tool_call"] = t
	}
}

type checkEnvelope struct {
	Check map[string]any `json:"check"`
}

func (r *checkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m checkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := r.body(ctx, &m, &diagHolder{&resp.Diagnostics})
	if resp.Diagnostics.HasError() {
		return
	}
	chk, ping, err := createCheck(ctx, r.c, body)
	if chk == nil {
		resp.Diagnostics.AddError("Creating the check failed", err.Error())
		return
	}
	r.fill(&m, chk)
	m.PingURL = types.StringNull()
	if ping != "" {
		m.PingURL = types.StringValue(ping)
	}
	// saved even on a rotate error, so the check isn't orphaned (it is tainted instead)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if err != nil {
		resp.Diagnostics.AddError("Creating the check failed", err.Error())
	}
}

func (r *checkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m checkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out checkEnvelope
	if err := r.c.do(ctx, "GET", "/v1/monitor/checks/"+m.ID.ValueString(), nil, &out); err != nil {
		if IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Reading the check failed", err.Error())
		return
	}
	r.fill(&m, out.Check)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *checkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st checkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := r.body(ctx, &m, &diagHolder{&resp.Diagnostics})
	if resp.Diagnostics.HasError() {
		return
	}
	var out checkEnvelope
	if err := r.c.do(ctx, "PUT", "/v1/monitor/checks/"+st.ID.ValueString(), body, &out); err != nil {
		resp.Diagnostics.AddError("Updating the check failed", err.Error())
		return
	}
	r.fill(&m, out.Check)
	m.PingURL = st.PingURL
	if rotates(st.Rotation, m.Rotation) {
		_, ping, err := rotateCheck(ctx, r.c, st.ID.ValueString())
		if err != nil {
			m.Rotation = st.Rotation // the old URL still works; the next apply retries
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
			resp.Diagnostics.AddError("Rotating the heartbeat URL failed", err.Error())
			return
		}
		m.PingURL = types.StringValue(ping)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *checkResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m checkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if err := r.c.do(ctx, "DELETE", "/v1/monitor/checks/"+m.ID.ValueString(), nil, nil); err != nil && !IsNotFound(err) {
		resp.Diagnostics.AddError("Deleting the check failed", err.Error())
	}
}

func (r *checkResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
