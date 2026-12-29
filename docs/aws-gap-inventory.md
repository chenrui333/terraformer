# AWS Provider Gap Inventory

Use the AWS gap inventory tool to compare Terraformer AWS resource coverage with
the Terraform AWS provider schema and docs/aws.md.

The tool is read-only. It does not call AWS APIs and does not change Terraformer
import behavior.

## Generate Provider Schema Input

Do not start the provider yourself. The
[qualification workflow](provider-architecture.md#isolation) exports its schema
in isolation:

~~~bash
gh workflow run qualify-providers.yml -R chenrui333/terraformer --ref main -f provider=aws
gh run download RUN_ID -R chenrui333/terraformer -n state-report
mv schemas/aws-*.json aws-provider-schema.json
~~~

## Run The Inventory

From the repository root:

~~~bash
go run ./tools/aws-gap-inventory \
  -provider-schema aws-provider-schema.json \
  -docs docs/aws.md \
  -aws-dir providers/aws \
  -skip-list providers/aws/unsupported_resources.json \
  -format markdown
~~~

Use -format json when another script needs structured output.
The summary counts unique resource types (`terraformer_types` and `docs_types`
in JSON). The detailed lists retain each service mapping, so a WAFv2 resource
available in both regional and CloudFront scopes has two rows but counts once.

If -provider-schema is omitted, the tool still audits docs/aws.md against
resource types detected in providers/aws/*.go, but it cannot report Terraform
AWS provider gaps.

## Classify The Gaps

Add -provider-source to explain every remaining gap. Check out the provider
version that produced the schema; the tool stops when the two do not match.

~~~bash
git clone --depth 1 --branch v6.75.0 \
  https://github.com/hashicorp/terraform-provider-aws /tmp/terraform-provider-aws
go run ./tools/aws-gap-inventory \
  -provider-schema aws-provider-schema.json \
  -provider-source /tmp/terraform-provider-aws \
  -format tsv
~~~

Each gap gets the first class that applies, in this order:

| Class | Meaning |
| --- | --- |
| `no-importer` | The provider defines no importer. |
| `service-retired-or-closed` | The provider deprecates the type, or AWS closed the service to new customers. |
| `import-format-mismatch` | The documented import ID differs from the one the importer parses. |
| `required-secret-or-write-only` | A required secret cannot be recovered from AWS. |
| `required-config-not-returned-by-read` | Another required argument cannot be recovered from AWS. |
| `action-or-runtime-data` | The type is an operation, output or running instance. |
| `account-or-organization-singleton` | The object exists by default or applies to a whole account, Region or organization. Import needs evidence that a user configured it. |
| `duplicate-owner` | An implemented type already manages the same object. |
| `safe-candidate-high-value` | No blocker found, and the type is widely used. |
| `safe-candidate-long-tail` | No blocker found. |

A `high` confidence result follows from the provider source, schema or tests
alone. A `medium` result relies on a judgment in
`tools/aws-gap-inventory/review.go`, or is a candidate whose import an upstream
acceptance test verifies. A `low` result has no such test. A safe class is a
starting point: the checks at the end of this page still apply.

The JSON and markdown formats also contain an import audit. It lists implemented
types with an import limitation, whose generator must seed the missing arguments
or document them, and `not-importable` skip-list records whose provider type has
gained an importer.

## Skip-List Format

Resources that cannot be imported safely should be recorded in
providers/aws/unsupported_resources.json instead of being added as misleading
Terraformer support. The canonical status vocabulary and definitions are in
[Unsupported Resource Metadata](unsupported-resources.md#status-values); this
AWS workflow does not define a separate status list.

~~~json
{
  "version": 1,
  "resources": [
    {
      "resource": "aws_example_resource",
      "service_family": "example",
      "reason": "Importability needs a dedicated design for parent-scoped discovery.",
      "evidence": "The AWS list API omits the parent identifier required by the Terraform provider importer.",
      "status": "deferred",
      "references": [
        "https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/example_resource",
        "https://github.com/chenrui333/terraformer/issues/338"
      ]
    }
  ]
}
~~~

Use the `not-importable` status when the provider has no importer, so that the
import audit can report the record once an importer exists.

Missing Terraformer support alone does not justify an unsupported-resource
record. Every record needs concrete evidence of the import limitation.
`deferred` is appropriate only after investigation identifies specific design
work; `unsupported` or a more specific status requires evidence of the actual
unsafe or non-viable behavior.

The provider schema lists resource types, not importer contracts. Before adding
an AWS resource importer or metadata record, verify:

- Terraform AWS provider importer support.
- The exact import ID and provider Read behavior.
- AWS list and read APIs, including pagination.
- Region or global ownership.
- Generated address uniqueness.
- Filter behavior.
- Deleted and otherwise unsupported states.
