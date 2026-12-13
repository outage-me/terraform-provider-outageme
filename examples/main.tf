terraform {
  required_providers {
    outageme = { source = "outage-me/outageme" }
  }
}

# OUTAGEME_API_KEY: an API key from the Keys tab of https://app.outage.me
provider "outageme" {}

# Prove you own the domain to unlock 1-minute, TCP and DNS checks on it.
resource "outageme_domain" "acme" {
  host = "acme.com"
}

# Publish the proof with any DNS provider, for example:
# resource "cloudflare_record" "outageme" {
#   zone_id = var.zone_id
#   name    = outageme_domain.acme.txt_name
#   type    = "TXT"
#   content = outageme_domain.acme.txt_value
# }

resource "outageme_domain_verification" "acme" {
  host = outageme_domain.acme.host
  # depends_on = [cloudflare_record.outageme]
}

resource "outageme_channel" "pager" {
  kind   = "pagerduty"
  target = var.pagerduty_routing_key
}

resource "outageme_check" "api" {
  name       = "Checkout API"
  url        = "https://api.acme.com/health"
  interval   = 1
  keyword    = "ok"
  locations  = ["us-east-1", "eu-west-2", "ap-southeast-1"]
  deps       = ["Stripe", "AWS"]
  sla        = 99.9
  channels   = [outageme_channel.pager.id]
  depends_on = [outageme_domain_verification.acme]
}

# Team plan: a write-only secret, used by name (never by value) from checks.
resource "outageme_secret" "api_token" {
  name  = "API_TOKEN"
  value = var.api_token
}

resource "outageme_check" "orders" {
  url = "https://api.acme.com/orders/health"
  auth {
    kind   = "bearer"
    secret = outageme_secret.api_token.name
  }
  depends_on = [outageme_domain_verification.acme]
}

# A multi-step API check (Team plan, verified hosts only).
resource "outageme_check" "login_flow" {
  type         = "api"
  name         = "Login flow"
  max_total_ms = 8000
  steps = jsonencode([
    {
      name    = "login"
      url     = "https://api.acme.com/login"
      method  = "POST"
      headers = { Authorization = "Bearer {{secret.API_TOKEN}}" }
      expect  = [200]
      extract = [{ name = "sid", from = "json", path = "$.session" }]
    },
    {
      name   = "session"
      url    = "https://api.acme.com/sessions/{{sid}}"
      assert = [{ source = "json", op = "eq", path = "$.active", value = true }]
    },
  ])
  depends_on = [outageme_secret.api_token, outageme_domain_verification.acme]
}

# A heartbeat: the nightly job calls ping_url; alert when it is 15 minutes late.
resource "outageme_check" "backup" {
  type     = "heartbeat"
  name     = "nightly-backup"
  cron     = "0 3 * * *"
  tz       = "Europe/Berlin"
  grace    = 900
  rotation = "1" # change to issue a new ping_url (the old one stops at once)
}

output "backup_ping_url" {
  value     = outageme_check.backup.ping_url
  sensitive = true
}

resource "outageme_maintenance_window" "deploys" {
  label   = "Sunday deploys"
  days    = [6]
  at      = "02:00"
  minutes = 30
}

resource "outageme_status_page" "acme" {
  slug      = "acme"
  title     = "Acme status"
  checks    = [outageme_check.api.id]
  published = true
}

variable "pagerduty_routing_key" {
  type      = string
  sensitive = true
}

variable "api_token" {
  type      = string
  sensitive = true
}
