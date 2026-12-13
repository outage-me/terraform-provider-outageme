---
page_title: "outageme_check"
---

# outageme_check

See the README table and `examples/main.tf`; the schema descriptions are in `terraform providers schema -json`.

`type` is `http` (default), `tcp`, `dns`, `api` (multi-step), `graphql` (a GraphQL
operation), `webhook` (a signed test event to your receiver), `mcp` (an MCP server), `model`
(an AI model API) or `heartbeat`; the newer ones have a section below. Attributes another type takes are refused at plan time.

## Locations

`locations` takes at least 3 of these. If you leave it out, the check runs from
`us-east-1`, `eu-west-2` and `ap-southeast-1`.

| Location | Where | Plan |
|---|---|---|
| `us-east-1` | Virginia | all |
| `eu-west-2` | London | all |
| `eu-central-1` | Frankfurt | all |
| `ap-south-1` | Mumbai | all |
| `ap-southeast-1` | Singapore | all |
| `sa-east-1` | São Paulo | paid |
| `us-west-2` | Oregon | paid |

São Paulo and Oregon are opt-in: on an organization without a paid plan the API refuses
them and `terraform apply` fails with that message. They start on the first check that
selects them, so the first results there arrive about a minute after `apply`.

```hcl
resource "outageme_check" "checkout" {
  url       = "https://shop.example.com/checkout"
  interval  = 1
  locations = ["us-east-1", "us-west-2", "sa-east-1"]
}
```

## Heartbeat checks (`type = "heartbeat"`)

Your own job calls the check instead of outage.me probing anything: no `url`, `host`,
`locations`, `interval` or `timeout`. Give `period` (seconds, 60 to 2678400) **or** `cron`
(5 fields or `@daily`, `@hourly`…, with an optional `tz`, default UTC), plus `grace`
(seconds late before it is down, 60 to 604800, default 300) and `max_run` (seconds from
`/start` to success, 0 = off).

`ping_url` (sensitive) is the URL the job calls with GET, POST or HEAD after each successful
run; append `/start` when a run begins and `/fail` to report a failure. The API returns it
only when the check is created or rotated (it stores a hash), so it lives in Terraform state
and nowhere else: protect your state, and pass it on as a sensitive value.

`rotation` is the "new URL" action. Set it, or change it to any new value (a date, a
counter), and apply: the check gets a new `ping_url` and **the old one stops working at
once**. Removing `rotation` does not rotate. An imported heartbeat has no `ping_url` until
you set `rotation`. Changing `type` to or from `heartbeat` replaces the check (the API
refuses that change in place).

```hcl
resource "outageme_check" "backup" {
  type     = "heartbeat"
  name     = "nightly-backup"
  cron     = "0 3 * * *"
  tz       = "Europe/Berlin"
  grace    = 900
  rotation = "2026-12" # change to get a new URL
}

# e.g. hand it to the job's secret store
# value = outageme_check.backup.ping_url
```

## Multi-step API checks (`type = "api"`)

Team plan; every host the steps call must be on a verified domain. `steps` is a JSON list
of 1 to 10 steps, written with `jsonencode()`. Each step has `url` and optionally `name`,
`method` (GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS), `headers`, `body`, `expect`,
`max_ms`, `follow`, `auth` (as the block below), `schema` (a JSON Schema the body must
match), `assert` (up to 20: `source` json/header/body, `op`, `path`/`header`, `value`) and
`extract` (up to 10: `name`, `from` json/header/regex, `path`/`header`/`pattern`). A later
step uses an extracted value as `{{name}}`; `{{$timestamp}}`, `{{$uuid}}` and
`{{$random}}` are built in; secrets go in headers and the body as `{{secret.NAME}}`, never in
a URL. `max_total_ms` limits the whole chain (0 = off, at most 40000). The full schema is
`STEP` in https://outage.me/openapi.json.

`steps` is compared by meaning: key order, whitespace and the defaults the API fills in
(`method = "GET"`, empty `headers`, `follow = false`…) never show as a diff. Switching
between `jsonencode()` and a hand-written JSON string shows one in-place update.

```hcl
resource "outageme_check" "login_flow" {
  type         = "api"
  name         = "Login flow"
  interval     = 5
  max_total_ms = 8000
  steps = jsonencode([
    {
      name    = "login"
      url     = "https://api.acme.com/login"
      method  = "POST"
      headers = { "Content-Type" = "application/json" }
      body    = jsonencode({ user = "probe", password = "{{secret.PROBE_PASSWORD}}" })
      expect  = [200]
      extract = [{ name = "token", from = "json", path = "$.token" }]
    },
    {
      name    = "profile"
      url     = "https://api.acme.com/me"
      headers = { Authorization = "Bearer {{token}}" }
      assert  = [{ source = "json", op = "eq", path = "$.user", value = "probe" }]
    },
  ])
  depends_on = [outageme_secret.probe_password]
}
```

## DNS check modes (`type = "dns"`)

A dns check on a verified domain looks up `record` (A, AAAA, CNAME, MX, TXT or NS) for `host`
and compares it with `answer` if set. Three optional modes report what every server said,
so an incident shows which one is wrong:

| Attribute | Mode |
|---|---|
| `resolvers` | Propagation: the record from at least 2 of `cloudflare`, `google`, `quad9` and `opendns`, asked from each location. Any disagreement is down (a stale NXDOMAIN included); a resolver that doesn't answer is ignored. A/AAAA values may differ by design (CDNs): set `answer` to pin one. |
| `authoritative = true` | The zone's own name servers, asked directly: unreachable or non-authoritative (lame) is down, different answers are down, different SOA serials only warn. |
| `dnssec = true` | Validation through Cloudflare and Google: bogus or unsigned is down; a signature that expires within `sig_warn_days` (1 to 30, default 7) warns and stays up. |

`resolvers` is a set: order doesn't matter, and the API's own order never shows as a diff
(the app's "all resolvers" reads back as the four names). `authoritative` and `dnssec` read
back as `false` when left out; `sig_warn_days` reads back as 7 with `dnssec` on and
removing it goes back to 7. It is refused without `dnssec`.

```hcl
resource "outageme_check" "www_dns" {
  type          = "dns"
  host          = "www.acme.com"
  record        = "A"
  answer        = "203.0.113.7"
  resolvers     = ["cloudflare", "google", "quad9", "opendns"]
  authoritative = true
  dnssec        = true
  sig_warn_days = 10
  depends_on    = [outageme_domain_verification.acme]
}
```

## GraphQL checks (`type = "graphql"`)

Team plan; `url` must be on a verified domain. Each run POSTs `{query, variables,
operationName}` the way your own client does and is down on an `errors` array (partial data
with errors included; a validation error about a field, argument or type that went away is
reported as `schema_drift`), an unexpected status (default 200; `expect` to change it), a
body without `data`, a response slower than `max_ms`, or a failed assertion.

- `query` is the document, at most 8 KB and plain GraphQL: values go in `variables`,
  secrets in `headers` (`{{secret.NAME}}`) or the `auth` block (as for http checks). It is
  compared without surrounding whitespace, so a heredoc's final newline is no diff.
- `variables` is a JSON object written with `jsonencode()`, at most 4 KB, no secrets;
  compared by meaning.
- `operation_name` picks the operation when the document has several (required then).
- A subscription is refused. A mutation needs `allow_mutation = true`: it runs every
  interval from every location, so use it only for a test record or an idempotent call.
- `assert` is `jsonencode([...])` of JSON-path assertions, as in api steps (`op`, `path`,
  `value`; `source` may be left out, it is always `json`), e.g. `$.data.viewer.id exists`.
- `headers` can't set Content-Type (it is `application/json`).
- `operation` (read-only) is the operation that runs: `query` or `mutation`.

These are checked at plan time.

```hcl
resource "outageme_check" "viewer" {
  type      = "graphql"
  url       = "https://api.acme.com/graphql"
  query     = <<-EOT
    query Viewer($n: Int) {
      viewer { id items(first: $n) { id } }
    }
  EOT
  variables = jsonencode({ n = 5 })
  max_ms    = 1500
  assert = jsonencode([
    { op = "exists", path = "$.data.viewer.id" },
  ])
  auth {
    kind   = "bearer"
    secret = outageme_secret.gql_token.name
  }
  depends_on = [outageme_domain_verification.acme]
}
```

## Authentication (`auth` block, http, graphql and mcp checks)

Team plan, verified domains only. The block names an `outageme_secret`; it never holds a
value. `kind` and `secret` are required.

| kind | Also takes |
|---|---|
| `bearer` | (nothing) |
| `header` | `header` (required) |
| `basic` | `username` (required; may use `{{secret.NAME}}`) |
| `oauth2` | `token_url` and `client_id` (required), `scope`, `audience`, `client_auth` (`post` default, or `basic`): client credentials, the token is cached until it expires. `token_url` must be on a verified domain or a known identity provider (Auth0, Okta, Cognito, Microsoft, Google) |
| `hmac` | `header` (default `X-Signature`), `algo` (`sha256` default, `sha1`, `sha512`), `encoding` (`hex` default, `base64`), `template` (from `{method} {path} {query} {body} {timestamp} {host}`, default `{timestamp}.{body}`), `prefix`, `timestamp_header` |

A field the kind doesn't take is refused at plan time. Reference the secret's `name`
attribute (not the literal name), so Terraform creates the secret before the check and
deletes the check before the secret.

```hcl
resource "outageme_check" "orders" {
  url = "https://api.acme.com/orders/health"
  auth {
    kind   = "bearer"
    secret = outageme_secret.api_token.name
  }
}
```

## Webhook receiver checks (`type = "webhook"`)

Team plan; the receiver's host must be on a verified domain. Every 15 minutes (the only
`interval`, so a receiver's queue is never flooded) outage.me POSTs a test event to `url`,
signed the way your provider signs it, and expects a 2xx (or your `expect` statuses, and
`keyword` in the answer, within `max_ms`). Each event carries the header
`X-OutageMe-Test: 1` and the field `"outage_me_test": true`, so your handler can drop it
after verifying the signature.

`event` is the test event as a JSON object written with `jsonencode()`, at most 8 KB; left
out, it is `{"type": "outage_me.test"}`. String values may use `{{$timestamp}}`, `{{$uuid}}`
and `{{$random}}`, never a secret. It is compared by meaning, like `steps`. `headers` are
plain values (the signature headers are added for you).

The `signing` block names the signing key's `outageme_secret`; no block means unsigned.

| scheme | Sends | Also takes |
|---|---|---|
| `stripe` | `Stripe-Signature: t=<ts>,v1=<hex HMAC-SHA256 of "<ts>.<body>">` | `secret` (required), `header` (default `Stripe-Signature`) |
| `standard` | Standard Webhooks (Svix, Clerk, Resend…): `webhook-id`, `webhook-timestamp`, `webhook-signature: v1,<base64>`; the key may start with `whsec_` | `secret` (required) |
| `hmac` | `header` = `prefix` + HMAC of `template` | `secret` (required), `header` (default `X-Signature`), `algo` (`sha256` default, `sha1`, `sha512`), `encoding` (`hex` default, `base64`), `template` (from `{body}` (required), `{timestamp}`, `{id}`; default `{body}`), `prefix`, `timestamp_header` (required when the template signs `{timestamp}`) |
| `none` | no signature | (nothing) |

`reject_bad_signature = true` also sends the event with a deliberately wrong signature: the
check goes down (`bad_signature_accepted`) if the receiver answers it with a 2xx. An
endpoint that stops verifying signatures is a security regression this catches. It needs a
signing scheme.

```hcl
# GitHub-style: X-Hub-Signature-256: sha256=<hex HMAC-SHA256 of the body>
resource "outageme_check" "github_hook" {
  type = "webhook"
  url  = "https://hooks.acme.com/github"
  event = jsonencode({
    zen  = "Keep it logically awesome."
    hook = { id = "{{$uuid}}", events = ["push"] }
  })
  headers = { "X-GitHub-Event" = "ping" }
  signing {
    scheme = "hmac"
    secret = outageme_secret.github_hook.name
    header = "X-Hub-Signature-256"
    prefix = "sha256="
  }
  reject_bad_signature = true
  depends_on           = [outageme_domain_verification.acme]
}

# Stripe-style, with the default test event
resource "outageme_check" "stripe_hook" {
  type = "webhook"
  url  = "https://hooks.acme.com/stripe"
  signing {
    scheme = "stripe"
    secret = outageme_secret.stripe_whsec.name
  }
}
```

## MCP server checks (`type = "mcp"`)

Team plan. Each run does the MCP handshake (`initialize`) and `tools/list` against `url`
(Streamable HTTP). `expect_tools` lists tool names that must be present (up to 50),
`expect_protocol` pins the protocol version the server answers (e.g. `2025-06-18`), and
`max_ms` limits the whole run.

A server on one of your verified domains also takes `headers`, an `auth` block (as for
http checks, below), `oauth_metadata = true` (check its RFC 9728 protected-resource
metadata and the authorization server it names) and a `tool_call` block. Any other server
(a third party you depend on) gets the read-only handshake and `tools/list` only, every 15
minutes; the API refuses the rest until you verify the domain.

`tool_call` calls one tool, only if the server annotates it `readOnlyHint`: `name`
(required), `arguments` (a JSON object, `jsonencode({...})`, at most 4 KB, no secrets) and
`assert` (`jsonencode([...])`, the same assertions as api steps: `source` json/header/body,
`op`, `path`/`header`, `value`). Both are compared by meaning.

```hcl
# a third-party server you depend on
resource "outageme_check" "vendor_mcp" {
  type         = "mcp"
  url          = "https://mcp.vendor.example/mcp"
  expect_tools = ["search"]
}

# your own server
resource "outageme_check" "our_mcp" {
  type            = "mcp"
  url             = "https://mcp.acme.com/mcp"
  interval        = 5
  expect_tools    = ["search", "fetch"]
  expect_protocol = "2025-06-18"
  oauth_metadata  = true
  auth {
    kind   = "bearer"
    secret = outageme_secret.mcp_token.name
  }
  tool_call {
    name      = "search"
    arguments = jsonencode({ query = "status", limit = 1 })
    assert = jsonencode([
      { source = "json", op = "eq", path = "$.isError", value = false },
    ])
  }
  depends_on = [outageme_domain_verification.acme]
}
```

## AI model API checks (`type = "model"`)

Team plan. Each run sends a minimal request ("Reply with OK.", at most 5 output tokens) to
the model with your own API key, kept in an `outageme_secret` named by `secret`, and records
success, total time and (with `stream`, the default) the time to the first token. The
check is down on a revoked key (`auth`), rate limiting, an error status, an error inside
the stream, an empty answer, or when slower than `max_ms` / `max_ttft_ms`.

`model_provider` is `openai`, `anthropic`, `gemini` (their own API hosts) or
`openai_compatible` (any `/v1/chat/completions` endpoint, given as `url`, on one of your
verified domains: the key is sent there). `model` is the model id. The tokens are billed to
you by your provider, so `interval` is 5 or 15 minutes (default 15); `calls_per_month`
(read-only) shows how many calls the check makes: 60 / interval x 24 x 30 x locations.

```hcl
resource "outageme_check" "claude" {
  type           = "model"
  model_provider = "anthropic"
  model          = "claude-haiku-4-5"
  secret         = outageme_secret.anthropic_key.name
  max_ttft_ms    = 2000
}

resource "outageme_check" "gateway" {
  type           = "model"
  model_provider = "openai_compatible"
  url            = "https://llm.acme.com/v1/chat/completions"
  model          = "llama-3.1-8b"
  secret         = outageme_secret.gateway_key.name
  interval       = 5
  depends_on     = [outageme_domain_verification.acme]
}

output "claude_calls_per_month" {
  value = outageme_check.claude.calls_per_month
}
```

## Import

`terraform import outageme_check.x <check_id>`. An imported check reads back the API's own
spelling (lower-case `algo`, sorted `expect`, `assert` with `source = "json"`, a graphql
`query` without a heredoc's final newline…), so the first
plan after an import may show one in-place update that changes nothing on the API.
