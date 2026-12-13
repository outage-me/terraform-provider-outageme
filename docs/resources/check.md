---
page_title: "outageme_check"
---

# outageme_check

See the README table and `examples/main.tf`; the schema descriptions are in `terraform providers schema -json`.

`type` is `http` (default), `tcp`, `dns`, `api` (multi-step, below) or `heartbeat` (below).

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

## Authentication (`auth` block, http checks)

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
