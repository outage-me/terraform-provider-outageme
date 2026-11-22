---
page_title: "outageme_check"
---

# outageme_check

See the README table and `examples/main.tf`; the schema descriptions are in `terraform providers schema -json`.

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
