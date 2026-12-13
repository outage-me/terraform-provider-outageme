---
page_title: "outageme_secret"
---

# outageme_secret

A write-only organization secret (Team plan; owners and admins) that checks use by name:
`auth { secret = ... }` on an http check, `auth` inside an api check's steps, or
`{{secret.NAME}}` in header values and request bodies. Up to 20 per organization.

```hcl
resource "outageme_secret" "api_token" {
  name  = "API_TOKEN"
  value = var.api_token # 4-4096 characters, one line
}

resource "outageme_check" "orders" {
  url = "https://api.acme.com/orders/health"
  auth {
    kind   = "bearer"
    secret = outageme_secret.api_token.name
  }
}
```

## Arguments

- `name` (required): a letter, then letters, digits or `_` (up to 64). Changing it replaces
  the secret.
- `value` (required, sensitive): changing it updates the secret in place; checks use the
  new value on their next run.

## Behaviour

- The API never returns a value. Terraform keeps the configured value in its state (treat
  the state as sensitive) and can't see a value changed in the app; it only notices a
  secret deleted there, and creates it again.
- Destroying a secret that a check still uses fails with "a check still uses this secret"
  (the API answers 409). Reference `outageme_secret.<name>.name` from your checks so
  Terraform changes them first.

## Import

```shell
terraform import outageme_secret.api_token API_TOKEN
```

Import sets only the name. The next apply writes the configured value.
