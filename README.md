# Terraform provider for outage.me Monitor

[![Terraform Registry](https://img.shields.io/badge/terraform%20registry-outage--me%2Foutageme-7B42BC?logo=terraform)](https://registry.terraform.io/providers/outage-me/outageme/latest)

Uptime checks on your own endpoints, run from up to 7 locations, DNS propagation,
name-server and DNSSEC checks, multi-step API, GraphQL and gRPC health checks, real-browser page-speed and scripted journey checks, webhook receiver, MCP server and AI model API checks, heartbeat (cron job) checks and
write-only org secrets, plus alert channels,
maintenance windows, domain ownership and your public status page, as code
(ADR 013 M3-2, #225). It is built on the `/v1/monitor` REST API
(https://outage.me/openapi.json, published while Monitor is on).

| Resource | What it manages |
|---|---|
| `outageme_check` | An http, tcp, dns (with propagation, authoritative and DNSSEC modes), multi-step `api`, `graphql`, `grpc` (health protocol), `browser` (page speed or a scripted journey), `webhook` (signed test event), `mcp` (MCP server), `model` (AI model API) or `heartbeat` check, with its alert rules (`sla`, `channels`, `alert_after`, `realert_min`, `escalate_min`, `escalate_to`); http, graphql and mcp checks take an `auth` block |
| `outageme_secret` | A write-only org secret (Team plan) that checks use by name: `auth`, or `{{secret.NAME}}` in headers and bodies |
| `outageme_channel` | email (an org member), Slack, Teams, signed webhook, PagerDuty, Opsgenie |
| `outageme_maintenance_window` | One-off (`start`/`end`) or weekly UTC (`days`/`at`/`minutes`) |
| `outageme_domain` | A domain to prove; exports `txt_name`/`txt_value` and `file_url`/`file_body` |
| `outageme_domain_verification` | Waits until the proof is found (like `aws_acm_certificate_validation`) |
| `outageme_status_page` | `https://outage.me/s/<slug>/`; destroying it unpublishes the page |

## Use

```hcl
terraform {
  required_providers {
    outageme = { source = "outage-me/outageme" }
  }
}

provider "outageme" {}   # api_key, or OUTAGEME_API_KEY
```

See `examples/main.tf`. Authentication: `api_key` or `OUTAGEME_API_KEY`; `org` manages
another organization you are a member of, at your role there.

Behaviour worth knowing:
- Channels, windows and domains have no update API: changing one replaces it. Channel
  targets and keys are write-only (the API never returns them), so Terraform can't see a
  change made in the app.
- Removing a rule field (`sla`, `channels`…) from a check clears it. Omit lists instead of
  writing `[]`.
- Until a domain is verified, checks on it are limited to a plain GET on port 80/443 every
  5 minutes or slower, at most 3; make such checks `depends_on` the verification.
- Heartbeats: `ping_url` (sensitive) is returned only at creation, so it lives in state.
  Set or change `rotation` to get a new one; the old URL stops at once.
- `steps` of an api or browser check, a webhook `event`, an mcp `tool_call`'s `arguments`
  and `assert`, and a graphql check's `variables` and `assert` are `jsonencode()` strings
  compared by meaning (key order, whitespace and API defaults never show as a diff).
- A dns check's `resolvers` is a set (the API's order is no diff). A graphql mutation needs
  `allow_mutation = true`; subscriptions are refused.
- A grpc check's metadata (`headers`) names are lower case; an upper-case name is refused at
  plan time (the API lower-cases it). Browser checks run every 15, 30 or 60 minutes, and v1
  runs them from Virginia (`us-east-1`) only: the provider leaves `locations` to the API, so
  new browser regions need no provider release.
- A model check's tokens are billed by your provider: `calls_per_month` (read-only) shows
  how many calls it makes. Its provider is `model_provider` (`provider` is a Terraform
  meta-argument).
- Secret values are write-only: Terraform keeps the configured value in state and can't
  see a change made in the app. Reference `outageme_secret.x.name` from checks so the
  secret is created first and deleted last.

## Develop

    go build -o ~/.terraform.d/dev/terraform-provider-outageme .
    go test ./...

and point Terraform at it with a `dev_overrides` block in `~/.terraformrc`.

## Release

Published from the public repository `outage-me/terraform-provider-outageme`
(created 2026-10-26 under marcioyoshida, moved to the outage-me org 2026-11-21; GitHub redirects the old URL). Copy this folder there and push a `vX.Y.Z` tag. Its
`.github/workflows/release.yml` runs GoReleaser and signs the checksums with the release
key (secrets `GPG_PRIVATE_KEY` and `PASSPHRASE`; public half in `signing-key.asc`,
fingerprint 9C2648181D863D9B8F7503FEA7F1D3C0A1D0CA16). Latest release: v0.7.1 (2026-12-15), docs only:
browser checks run from 1 to 3 `locations` (cross-location vote, limits apply in every
location); no schema change. v0.7.0 (2026-12-13):
`outageme_check` types `grpc` (#305: `host`, `port`, `tls`, `service`, metadata `headers`,
`cert_warn_days`, `max_ms`) and `browser` (#226/#227: `mode` pagespeed|transaction, `url`,
`steps`, `viewport`, `waterfall`, `allow_hosts`, `max_lcp_ms`, `max_load_ms`, `max_ttfb_ms`,
`max_bytes`, `max_requests`, `max_cls`, `max_total_ms`, `trend_pct`), read-only `hosts` and
`secret_refs`. Upgrade note: an `api` check's `max_total_ms` left out of the config now plans 0
(off) instead of keeping a value set in the app. v0.6.0 (2026-12-13):
`outageme_check` dns modes (#298: `resolvers`, `authoritative`, `dnssec`, `sig_warn_days`)
and type `graphql` (#305: `query`, `variables`, `operation_name`, `allow_mutation`, `assert`,
`auth`, read-only `operation`). v0.5.0 (2026-12-13):
`outageme_check` types `webhook` (#304: `event`, `signing` block, `reject_bad_signature`),
`mcp` (#306: `expect_tools`, `expect_protocol`, `oauth_metadata`, `auth`, `tool_call` block)
and `model` (#306: `model_provider`, `model`, `secret`, `stream`, `max_ttft_ms`, read-only
`calls_per_month`); a configured `expect` order no longer fails the apply. v0.4.0 (2026-12-13): heartbeat checks with `ping_url` and
`rotation` (#296), `outageme_secret` and the http check `auth` block (#303), multi-step
`api` checks with `steps` and `max_total_ms` (#302). v0.3.0 (2026-11-22): São Paulo and Oregon as paid opt-in locations (#308). v0.2.0 (2026-11-21) was the first with the `outage-me/outageme` address.

Terraform Registry: published 2026-11-21 as
[`outage-me/outageme`](https://registry.terraform.io/providers/outage-me/outageme/latest)
(community tier, Logging & Monitoring). The registry webhook ingests every new `v*` tag
on the public repository by itself; signing key id A7F1D3C0A1D0CA16.
