package provider

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// v0.7.0: the grpc check type (#305, src/monitor/grpccheck.py) and the browser check type
// (#226/#227, src/monitor/browsercheck.py). As in check_v06.go, the checks below mirror the
// server's validation so a mistake shows at plan time; the API remains the judge. Browser
// locations are deliberately NOT checked here: v1 runs from us-east-1 only, and the API
// says so, so new browser regions need no provider release.

// ---- plan modifiers ------------------------------------------------------------------

// typeBoolDefaultPlan plans an Optional+Computed bool the API always stores on its own
// check type (grpc tls): left out, it is def there and null on the other types.
type typeBoolDefaultPlan struct {
	typ string
	def bool
}

func (p typeBoolDefaultPlan) Description(context.Context) string {
	return fmt.Sprintf("%t when unset on a %s check, null on other types.", p.def, p.typ)
}

func (p typeBoolDefaultPlan) MarkdownDescription(ctx context.Context) string {
	return p.Description(ctx)
}

func (p typeBoolDefaultPlan) PlanModifyBool(ctx context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	typ, ok := configType(ctx, req.Config, &resp.Diagnostics)
	switch {
	case !ok:
		resp.PlanValue = types.BoolUnknown()
	case typ == p.typ:
		resp.PlanValue = types.BoolValue(p.def)
	default:
		resp.PlanValue = types.BoolNull()
	}
}

// typeStringPlan: as typeBoolDefaultPlan, for a string (browser mode and viewport).
type typeStringPlan struct{ typ, def string }

func (p typeStringPlan) Description(context.Context) string {
	return fmt.Sprintf("%q when unset on a %s check, null on other types.", p.def, p.typ)
}

func (p typeStringPlan) MarkdownDescription(ctx context.Context) string { return p.Description(ctx) }

func (p typeStringPlan) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	typ, ok := configType(ctx, req.Config, &resp.Diagnostics)
	switch {
	case !ok:
		resp.PlanValue = types.StringUnknown()
	case typ == p.typ:
		resp.PlanValue = types.StringValue(p.def)
	default:
		resp.PlanValue = types.StringNull()
	}
}

// typeInt64Plan: as typeBoolDefaultPlan, for an int with a default per check type (the
// browser thresholds and waterfall; max_total_ms on api and browser checks).
type typeInt64Plan struct{ defaults map[string]int64 }

func (p typeInt64Plan) Description(context.Context) string {
	return "The API's default when unset on the check types that take it, null on the others."
}

func (p typeInt64Plan) MarkdownDescription(ctx context.Context) string { return p.Description(ctx) }

func (p typeInt64Plan) PlanModifyInt64(ctx context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	typ, ok := configType(ctx, req.Config, &resp.Diagnostics)
	if !ok {
		resp.PlanValue = types.Int64Unknown()
		return
	}
	if d, has := p.defaults[typ]; has {
		resp.PlanValue = types.Int64Value(d)
	} else {
		resp.PlanValue = types.Int64Null()
	}
}

// typeFloat64Plan: as typeBoolDefaultPlan, for a float (browser max_cls).
type typeFloat64Plan struct {
	typ string
	def float64
}

func (p typeFloat64Plan) Description(context.Context) string {
	return fmt.Sprintf("%g when unset on a %s check, null on other types.", p.def, p.typ)
}

func (p typeFloat64Plan) MarkdownDescription(ctx context.Context) string { return p.Description(ctx) }

func (p typeFloat64Plan) PlanModifyFloat64(ctx context.Context, req planmodifier.Float64Request, resp *planmodifier.Float64Response) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	typ, ok := configType(ctx, req.Config, &resp.Diagnostics)
	switch {
	case !ok:
		resp.PlanValue = types.Float64Unknown()
	case typ == p.typ:
		resp.PlanValue = types.Float64Value(p.def)
	default:
		resp.PlanValue = types.Float64Null()
	}
}

// grpcTLSPlan plans an int a grpc check derives from tls when it is left out: port (443,
// or 80 for plaintext h2c) and cert_warn_days (30, or 0: no certificate). On other check
// types it leaves port alone (tcp, http and the rest keep their behaviour) and makes
// cert_warn_days null (nullElsewhere).
type grpcTLSPlan struct {
	tls, plain    int64
	nullElsewhere bool
}

func (p grpcTLSPlan) Description(context.Context) string {
	return fmt.Sprintf("grpc checks: %d when unset (%d with tls = false).", p.tls, p.plain)
}

func (p grpcTLSPlan) MarkdownDescription(ctx context.Context) string { return p.Description(ctx) }

func (p grpcTLSPlan) PlanModifyInt64(ctx context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	typ, ok := configType(ctx, req.Config, &resp.Diagnostics)
	if !ok {
		if p.nullElsewhere {
			resp.PlanValue = types.Int64Unknown()
		}
		return
	}
	if typ != "grpc" {
		if p.nullElsewhere {
			resp.PlanValue = types.Int64Null()
		}
		return
	}
	var tls types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("tls"), &tls)...)
	switch {
	case tls.IsUnknown():
		resp.PlanValue = types.Int64Unknown()
	case tls.IsNull() || tls.ValueBool():
		resp.PlanValue = types.Int64Value(p.tls)
	default:
		resp.PlanValue = types.Int64Value(p.plain)
	}
}

// ---- body and read-back ----------------------------------------------------------------

// v07Body adds the grpc and browser fields to an API body.
func (r *checkResource) v07Body(ctx context.Context, m *checkModel, b map[string]any, resp *diagHolder) {
	for k, v := range map[string]types.String{"service": m.Service, "mode": m.Mode, "viewport": m.Viewport} {
		putStr(b, k, v)
	}
	putBool(b, "tls", m.TLS)
	for k, v := range map[string]types.Int64{"cert_warn_days": m.CertWarnDays, "waterfall": m.Waterfall,
		"max_lcp_ms": m.MaxLCPMs, "max_load_ms": m.MaxLoadMs, "max_ttfb_ms": m.MaxTTFBMs, "max_bytes": m.MaxBytes,
		"max_requests": m.MaxRequests, "trend_pct": m.TrendPct} {
		putInt(b, k, v)
	}
	putFloat(b, "max_cls", m.MaxCLS)
	if known(m.AllowHosts) {
		var hs []string
		resp.d.Append(m.AllowHosts.ElementsAs(ctx, &hs, false)...)
		b["allow_hosts"] = hs
	}
}

// fillV07 maps the stored grpc and browser fields back (null on the other types).
func fillV07(m *checkModel, c map[string]any, priorService types.String) {
	typ := fmt.Sprint(c["type"])
	m.TLS, m.CertWarnDays = types.BoolNull(), types.Int64Null()
	m.Service = types.StringNull()
	if typ == "grpc" {
		m.TLS = types.BoolValue(true)
		if v, ok := c["tls"].(bool); ok {
			m.TLS = types.BoolValue(v)
		}
		m.CertWarnDays = withDefault(jInt(c, "cert_warn_days"), 0)
		m.Service = serviceFromAPI(c, priorService)
	}
	m.Mode, m.Viewport, m.Waterfall = types.StringNull(), types.StringNull(), types.Int64Null()
	m.AllowHosts = types.SetNull(types.StringType)
	ints := map[string]*types.Int64{"max_lcp_ms": &m.MaxLCPMs, "max_load_ms": &m.MaxLoadMs,
		"max_ttfb_ms": &m.MaxTTFBMs, "max_bytes": &m.MaxBytes, "max_requests": &m.MaxRequests, "trend_pct": &m.TrendPct}
	for _, p := range ints {
		*p = types.Int64Null()
	}
	m.MaxCLS = types.Float64Null()
	if typ == "browser" {
		m.Mode, m.Viewport, m.Waterfall = jStr(c, "mode"), jStr(c, "viewport"), jInt(c, "waterfall")
		m.AllowHosts = jStrSet(c, "allow_hosts")
		// the thresholds are stored only when set: absent is 0 (off)
		for k, p := range ints {
			*p = withDefault(jInt(c, k), 0)
		}
		m.MaxCLS = jFloat(c, "max_cls")
		if m.MaxCLS.IsNull() {
			m.MaxCLS = types.Float64Value(0)
		}
	}
	m.Hosts, m.SecretRefs = jStrList(c, "hosts"), jStrList(c, "secret_refs")
}

// serviceFromAPI: the API trims the service; a configured one equal but for surrounding
// whitespace (or an explicit "") keeps its spelling.
func serviceFromAPI(c map[string]any, prior types.String) types.String {
	v, _ := c["service"].(string)
	if known(prior) && strings.TrimSpace(prior.ValueString()) == v {
		return prior
	}
	if v == "" {
		return types.StringNull()
	}
	return types.StringValue(v)
}

func jStrSet(m map[string]any, k string) types.Set {
	raw, _ := m[k].([]any)
	if len(raw) == 0 {
		return types.SetNull(types.StringType)
	}
	vals := make([]attr.Value, 0, len(raw))
	for _, x := range raw {
		vals = append(vals, types.StringValue(fmt.Sprint(x)))
	}
	return types.SetValueMust(types.StringType, vals)
}

// ---- grpc (#305) ---------------------------------------------------------------------

const (
	defaultCertWarnDays = 30
	maxGRPCService      = 200
	maxHeaders          = 10
	maxHeaderValue      = 1024
	maxTimeoutS         = 30
)

var (
	// grpccheck._SERVICE_RE: printable ASCII, no spaces
	grpcService = regexp.MustCompile(`^[\x21-\x7e]*$`)
	// grpccheck._RESERVED: set by gRPC itself (and grpc-*)
	grpcReserved = []string{"te", "content-type", "user-agent", "authority", "path", "method", "scheme"}
	// model._BANNED_HEADERS
	bannedHeaders = []string{"host", "content-length", "transfer-encoding", "connection", "upgrade"}
	hostName      = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
)

// hostProblem: the API lower-cases a host name and drops a trailing dot, so a host written
// any other way would read back changed (and a configured value must come back as is).
func hostProblem(what, h string) string {
	switch {
	case h != strings.ToLower(strings.TrimSpace(h)) || strings.HasSuffix(h, "."):
		return fmt.Sprintf("%s: write %q in lower case, without spaces or a trailing dot (the API stores it that way)", what, h)
	case !hostName.MatchString(h) || isIPLiteral(h):
		return fmt.Sprintf("%s: %q is not a host name (an IP address is refused: ownership is proven per host)", what, h)
	}
	return ""
}

var ipv4ish = regexp.MustCompile(`^[0-9.]+$`)

func isIPLiteral(h string) bool { return ipv4ish.MatchString(h) || strings.Contains(h, ":") }

func intRange(out []string, v types.Int64, what string, lo, hi int64) []string {
	if known(v) && (v.ValueInt64() < lo || v.ValueInt64() > hi) {
		out = append(out, fmt.Sprintf("%s is %d to %d", what, lo, hi))
	}
	return out
}

func grpcProblems(m *checkModel) []string {
	var out []string
	switch h := m.Host; {
	case h.IsNull():
		out = append(out, "a grpc check needs host: the server's host name, on a verified domain")
	case !h.IsUnknown():
		if p := hostProblem("host", h.ValueString()); p != "" {
			out = append(out, p)
		}
	}
	out = intRange(out, m.Port, "port", 1, 65535)
	if v := m.Service; known(v) {
		s := strings.TrimSpace(v.ValueString())
		if len(s) > maxGRPCService {
			out = append(out, fmt.Sprintf("service is at most %d characters", maxGRPCService))
		} else if !grpcService.MatchString(s) || strings.Contains(s, "{{") {
			out = append(out, "service is a gRPC service name, e.g. my.package.Orders (leave it out for the whole server)")
		}
	}
	out = append(out, grpcMetadataProblems(m.Headers)...)
	out = intRange(out, m.CertWarnDays, "cert_warn_days", 0, 365)
	if known(m.CertWarnDays) && m.CertWarnDays.ValueInt64() != 0 && known(m.TLS) && !m.TLS.ValueBool() {
		out = append(out, "cert_warn_days needs tls: a plaintext (h2c) check has no certificate")
	}
	if v := m.Interval; known(v) && v.ValueInt64() != 1 && v.ValueInt64() != 5 && v.ValueInt64() != 15 {
		out = append(out, "a grpc check runs every 1, 5 or 15 minutes")
	}
	out = intRange(out, m.Timeout, "timeout", 1, maxTimeoutS)
	out = intRange(out, m.MaxMs, "max_ms", 0, maxTimeoutS*1000)
	return out
}

// grpcMetadataProblems: gRPC metadata names are lower case (HTTP/2), and the API stores
// them lower-cased, so an upper-case name would read back changed: it is refused here
// instead of showing a diff after every apply.
func grpcMetadataProblems(h types.Map) []string {
	if !known(h) {
		return nil
	}
	var out []string
	if len(h.Elements()) > maxHeaders {
		out = append(out, fmt.Sprintf("headers: up to %d metadata entries", maxHeaders))
	}
	keys := make([]string, 0, len(h.Elements()))
	for k := range h.Elements() {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		lk := strings.ToLower(k)
		switch {
		case !headerName.MatchString(k):
			out = append(out, fmt.Sprintf("headers: %q is not a metadata name (letters, digits and -)", k))
		case contains(bannedHeaders, lk):
			out = append(out, fmt.Sprintf("headers: %s is not allowed", k))
		case contains(grpcReserved, lk) || strings.HasPrefix(lk, "grpc-"):
			out = append(out, fmt.Sprintf("headers: %s is set by gRPC itself", k))
		case k != lk:
			out = append(out, fmt.Sprintf("headers: gRPC metadata names are lower case: write %q", lk))
		}
		if s, ok := h.Elements()[k].(types.String); ok && known(s) {
			if v := s.ValueString(); len(v) > maxHeaderValue || strings.ContainsAny(v, "\r\n") {
				out = append(out, fmt.Sprintf("headers: the value of %s is one line of at most %d characters", k, maxHeaderValue))
			}
		}
	}
	return out
}

// ---- browser (#226/#227) -------------------------------------------------------------

const (
	defaultWaterfall = 10
	maxWaterfall     = 20
	maxBrowserSteps  = 25
	maxAllowHosts    = 5
	maxSelector      = 300
	maxText          = 200
	maxFill          = 512
	maxWaitMs        = 10000
	maxBrowserMs     = 60000
)

var (
	browserModes     = []string{"pagespeed", "transaction"}
	browserViewports = []string{"desktop", "mobile"}
	browserIntervals = []int64{15, 30, 60}
	browserActions   = []string{"goto", "click", "fill", "press", "wait_for", "expect_text", "expect_url", "expect_visible"}
	waitStates       = []string{"visible", "hidden", "attached", "detached"}
	// browsercheck._step's known fields, and the ones each action uses besides
	// action, name and timeout (the API drops the others silently)
	stepFields = map[string][]string{
		"goto": {"url"}, "click": {"selector"}, "expect_visible": {"selector"}, "fill": {"selector", "value"},
		"press": {"key", "selector"}, "wait_for": {"selector", "state", "ms"}, "expect_text": {"text", "selector"},
		"expect_url": {"contains"},
	}
	selectorEngines = []string{"css", "text", "xpath", "id", "data-testid", "role", "nth", "visible"}
	selectorEngine  = regexp.MustCompile(`^\s*([A-Za-z0-9_+:*-]+)\s*=`)
	keyName         = regexp.MustCompile(`^(?:(?:Control|Shift|Alt|Meta|ControlOrMeta)\+){0,3}` +
		`(?:[A-Za-z0-9]|F[1-9]|F1[0-2]|Enter|Tab|Escape|Backspace|Delete|Insert|` +
		`ArrowUp|ArrowDown|ArrowLeft|ArrowRight|Home|End|PageUp|PageDown)$`)
)

// isBrowserSteps: browser steps have an action; api steps never do.
func isBrowserSteps(list []any) bool {
	for _, st := range list {
		if m, ok := st.(map[string]any); ok {
			if _, has := m["action"]; has {
				return true
			}
		}
	}
	return false
}

// pyText is Python's str(x if x is not None else "") for a decoded JSON value.
func pyText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return pyStr(v)
}

// canonBrowserStep mirrors browsercheck._step: the fields an action keeps, trimmed where
// the API trims, wait_for's state defaulted, and without the derived host and secret_refs.
func canonBrowserStep(st map[string]any) map[string]any {
	act := strings.TrimSpace(pyStr(st["action"]))
	out := map[string]any{"action": act}
	if n := strings.TrimSpace(pyStr(st["name"])); n != "" {
		out["name"] = n
	}
	if t := st["timeout"]; t != nil && t != "" {
		out["timeout"] = pyInt(t)
	}
	trimmed := func(k string) string { return strings.TrimSpace(pyStr(st[k])) }
	optSelector := func() {
		if pyTruthy(st["selector"]) {
			out["selector"] = trimmed("selector")
		}
	}
	switch act {
	case "goto":
		out["url"] = trimmed("url")
	case "click", "expect_visible":
		out["selector"] = trimmed("selector")
	case "fill":
		out["selector"], out["value"] = trimmed("selector"), pyText(st["value"])
	case "press":
		out["key"] = trimmed("key")
		optSelector()
	case "wait_for":
		if pyTruthy(st["selector"]) {
			state := pyStr(st["state"])
			if state == "" {
				state = "visible"
			}
			out["selector"], out["state"] = trimmed("selector"), state
		} else {
			out["ms"] = pyInt(st["ms"])
		}
	case "expect_text":
		out["text"] = pyText(st["text"])
		optSelector()
	case "expect_url":
		out["contains"] = pyText(st["contains"])
	}
	return out
}

func selectorProblem(where string, raw any) string {
	s := strings.TrimSpace(pyStr(raw))
	switch {
	case s == "":
		return where + ": give a selector"
	case len(s) > maxSelector || strings.ContainsAny(s, "\r\n"):
		return fmt.Sprintf("%s: a selector is one line of at most %d characters", where, maxSelector)
	case strings.Contains(s, "{{"):
		return where + ": a selector can't use {{...}} (secrets go in fill values only)"
	}
	for _, part := range strings.Split(s, ">>") {
		if m := selectorEngine.FindStringSubmatch(part); m != nil && !contains(selectorEngines, strings.ToLower(m[1])) {
			return fmt.Sprintf("%s: selector engine %q is not allowed (use css, text, xpath, id, data-testid or role)", where, m[1])
		}
	}
	return ""
}

func plainProblem(where, what string, raw any, limit int) string {
	s := pyText(raw)
	switch {
	case strings.TrimSpace(s) == "":
		return fmt.Sprintf("%s: give the %s", where, what)
	case len(s) > limit || strings.ContainsAny(s, "\r\n"):
		return fmt.Sprintf("%s: the %s is one line of at most %d characters", where, what, limit)
	case strings.Contains(s, "{{"):
		return fmt.Sprintf("%s: the %s can't use {{...}} (secrets go in fill values only)", where, what)
	}
	return ""
}

// pageURLProblem mirrors browsercheck._url (the verified-domain test is the API's).
func pageURLProblem(where, raw string) string {
	s := strings.TrimSpace(raw)
	u, err := url.Parse(s)
	switch {
	case len(s) > 2048:
		return where + ": the URL is at most 2048 characters"
	case strings.Contains(s, "{{"):
		return where + ": the URL is fixed (no variables or secrets)"
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "":
		return where + ": the URL must start with http:// or https://"
	case u.User != nil || strings.Contains(u.Host, "@"):
		return where + ": no credentials in the URL; use a fill step with a secret"
	}
	return ""
}

// browserStepProblems mirrors browsercheck._step, and also refuses a field the action
// doesn't use (the API drops it silently).
func browserStepProblems(list []any) []string {
	var out []string
	add := func(p string) {
		if p != "" {
			out = append(out, p)
		}
	}
	for i, raw := range list {
		st, _ := raw.(map[string]any)
		where := fmt.Sprintf("steps: step %d", i+1)
		act := strings.TrimSpace(pyStr(st["action"]))
		uses, ok := stepFields[act]
		if !ok {
			add(where + ": action is one of " + strings.Join(browserActions, ", "))
			continue
		}
		var keys []string
		for k := range st {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			switch {
			case k == "action" || k == "name" || k == "timeout":
			case !contains([]string{"selector", "url", "value", "key", "state", "ms", "text", "contains"}, k):
				add(fmt.Sprintf("%s: unknown field %q (browser steps are declarative only)", where, k))
			case st[k] != nil && !contains(uses, k):
				add(fmt.Sprintf("%s: %s doesn't use %s", where, act, k))
			}
		}
		if len(strings.TrimSpace(pyStr(st["name"]))) > 40 {
			add(where + ": the name is at most 40 characters")
		}
		if t := st["timeout"]; t != nil && t != "" {
			if n := pyInt(t); n < 1 || n > maxTimeoutS {
				add(fmt.Sprintf("%s: timeout is 1 to %d seconds", where, maxTimeoutS))
			}
		}
		switch act {
		case "goto":
			add(pageURLProblem(where, pyStr(st["url"])))
		case "click", "expect_visible":
			add(selectorProblem(where, st["selector"]))
		case "fill":
			add(selectorProblem(where, st["selector"]))
			v := pyText(st["value"])
			if len(v) > maxFill || strings.ContainsAny(v, "\r\n") {
				add(fmt.Sprintf("%s: a fill value is one line of at most %d characters", where, maxFill))
			} else if strings.Contains(secretRef.ReplaceAllString(v, ""), "{{") {
				add(where + ": a fill value may use {{secret.NAME}} and nothing else in braces")
			}
		case "press":
			if !keyName.MatchString(strings.TrimSpace(pyStr(st["key"]))) {
				add(where + ": key is a key name like Enter, Tab, ArrowDown or Control+a")
			}
			if pyTruthy(st["selector"]) {
				add(selectorProblem(where, st["selector"]))
			}
		case "wait_for":
			if pyTruthy(st["selector"]) {
				add(selectorProblem(where, st["selector"]))
				if s := pyStr(st["state"]); s != "" && !contains(waitStates, s) {
					add(where + ": state is one of " + strings.Join(waitStates, ", "))
				}
				if st["ms"] != nil {
					add(where + ": wait_for takes a selector (and state) or ms, not both")
				}
			} else {
				if st["state"] != nil {
					add(where + ": state needs a selector")
				}
				if n := pyInt(st["ms"]); n < 1 || n > maxWaitMs {
					add(fmt.Sprintf("%s: wait for a selector, or a number of ms (1 to %d)", where, maxWaitMs))
				}
			}
		case "expect_text":
			add(plainProblem(where, "text", st["text"], maxText))
			if pyTruthy(st["selector"]) {
				add(selectorProblem(where, st["selector"]))
			}
		case "expect_url":
			add(plainProblem(where, "URL part", st["contains"], 512))
		}
	}
	return out
}

func browserProblems(m *checkModel) []string {
	var out []string
	switch u := m.URL; {
	case u.IsNull():
		out = append(out, "a browser check needs url: the page to load, on a verified domain")
	case !u.IsUnknown():
		if p := pageURLProblem("url", u.ValueString()); p != "" {
			out = append(out, p)
		}
	}
	mode := "pagespeed"
	switch v := m.Mode; {
	case v.IsUnknown():
		mode = ""
	case !v.IsNull():
		mode = v.ValueString()
		if !contains(browserModes, mode) {
			out = append(out, "mode is pagespeed or transaction")
			mode = ""
		}
	}
	if v := m.Viewport; known(v) && !contains(browserViewports, v.ValueString()) {
		out = append(out, "viewport is desktop or mobile")
	}
	if v := m.Interval; known(v) {
		ok := false
		for _, n := range browserIntervals {
			ok = ok || v.ValueInt64() == n
		}
		if !ok {
			out = append(out, "a browser check runs every 15, 30 or 60 minutes")
		}
	}
	out = intRange(out, m.Timeout, "timeout", 1, maxTimeoutS)
	out = intRange(out, m.Waterfall, "waterfall", 1, maxWaterfall)
	for _, t := range []struct {
		v    types.Int64
		name string
		hi   int64
	}{{m.MaxLCPMs, "max_lcp_ms", maxBrowserMs}, {m.MaxLoadMs, "max_load_ms", maxBrowserMs},
		{m.MaxTTFBMs, "max_ttfb_ms", maxBrowserMs}, {m.MaxBytes, "max_bytes", 200 * 1024 * 1024},
		{m.MaxRequests, "max_requests", 5000}, {m.MaxTotalMs, "max_total_ms", maxBrowserMs}} {
		out = intRange(out, t.v, t.name, 0, t.hi)
	}
	if v := m.MaxCLS; known(v) {
		f := v.ValueFloat64()
		if f < 0 || f > 10 {
			out = append(out, "max_cls is 0 to 10")
		} else if math.Abs(f*1000-math.Round(f*1000)) > 1e-6 {
			out = append(out, "max_cls has at most 3 decimals (the API rounds it)")
		}
	}
	if v := m.TrendPct; known(v) && v.ValueInt64() != 0 {
		switch n := v.ValueInt64(); {
		case n < 10 || n > 500:
			out = append(out, "trend_pct is 10 to 500 (smaller swings are noise), or 0 for off")
		case mode == "transaction":
			out = append(out, "trend_pct is for page-speed checks (mode pagespeed)")
		}
	}
	if known(m.AllowHosts) {
		els := m.AllowHosts.Elements()
		if len(els) > maxAllowHosts {
			out = append(out, fmt.Sprintf("allow_hosts is up to %d host names", maxAllowHosts))
		}
		var hs []string
		for _, e := range els {
			if s, ok := e.(types.String); ok && known(s) {
				hs = append(hs, s.ValueString())
			}
		}
		sort.Strings(hs)
		for _, h := range hs {
			if p := hostProblem("allow_hosts", h); p != "" {
				out = append(out, p)
			}
		}
	}
	switch {
	case mode == "transaction" && m.Steps.IsNull():
		out = append(out, "a transaction check needs steps: jsonencode([{ action = \"click\", selector = \"...\" }, ...])")
	case mode == "pagespeed" && !m.Steps.IsNull():
		out = append(out, "steps are for transaction checks: set mode = \"transaction\"")
	}
	if !m.Steps.IsNull() && !m.Steps.IsUnknown() {
		if list, err := parseSteps(m.Steps.ValueString()); err == nil {
			if !isBrowserSteps(list) {
				out = append(out, "steps: a browser step has an action: "+strings.Join(browserActions, ", "))
			} else {
				out = append(out, browserStepProblems(list)...)
			}
		}
	}
	return out
}
