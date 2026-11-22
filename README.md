# Terraform provider for outage.me Monitor

[![Terraform Registry](https://img.shields.io/badge/terraform%20registry-outage--me%2Foutageme-7B42BC?logo=terraform)](https://registry.terraform.io/providers/outage-me/outageme/latest)

Uptime checks on your own endpoints, run from up to 7 locations, plus alert channels,
maintenance windows, domain ownership and your public status page, as code
(ADR 013 M3-2, #225). It is built on the `/v1/monitor` REST API
(https://outage.me/openapi.json, published while Monitor is on).

| Resource | What it manages |
|---|---|
| `outageme_check` | An http, tcp or dns check, with its alert rules (`sla`, `channels`, `alert_after`, `realert_min`, `escalate_min`, `escalate_to`) |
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

## Develop

    go build -o ~/.terraform.d/dev/terraform-provider-outageme .
    go test ./...

and point Terraform at it with a `dev_overrides` block in `~/.terraformrc`.

## Release

Published from the public repository `outage-me/terraform-provider-outageme`
(created 2026-10-26 under marcioyoshida, moved to the outage-me org 2026-11-21; GitHub redirects the old URL). Copy this folder there and push a `vX.Y.Z` tag. Its
`.github/workflows/release.yml` runs GoReleaser and signs the checksums with the release
key (secrets `GPG_PRIVATE_KEY` and `PASSPHRASE`; public half in `signing-key.asc`,
fingerprint 9C2648181D863D9B8F7503FEA7F1D3C0A1D0CA16). Latest release: v0.3.0 (2026-11-22): São Paulo and Oregon as paid opt-in locations (#308). v0.2.0 (2026-11-21) was the first with the `outage-me/outageme` address.

Terraform Registry: published 2026-11-21 as
[`outage-me/outageme`](https://registry.terraform.io/providers/outage-me/outageme/latest)
(community tier, Logging & Monitoring). The registry webhook ingests every new `v*` tag
on the public repository by itself; signing key id A7F1D3C0A1D0CA16.
