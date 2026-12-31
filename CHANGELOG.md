# Changelog

## Unreleased

**Imports wait when a service limits their requests.** Google Cloud, GitHub, Okta
and IBM Cloud imports no longer fail at the first limit. Cloudflare imports stay
below the limit from the start.

A saved plan is now checked completely before the first file is written. And
`upgrade-review` compares values, so it shows more of what a new version changes
before you use its output.

### Upgrading from 0.23.0

From an earlier version, follow the upgrade steps of the releases in between first.

1. **Finish or repeat your saved plans.** Only the version that saved a plan can
   replay it. Replay it with 0.23.0, or save a new one with this version. Move an
   old `plan.json` away before you run `terraformer plan` for the same folder.
   Otherwise the command stops.
2. **Import into a new directory and compare.** Run `terraformer upgrade-review` on
   your old and new output. Regenerated files can differ: they have more empty
   values, most of them for Kubernetes workloads, Keycloak realms and Google Cloud.
3. **Do not apply a plan that destroys objects missing from a new import.** Now left
   out:
   * Keycloak realms without a known SSL policy. Set the policy in Keycloak and
     import again.
   * Okta identity providers, event hooks and group rules without a known status.

   Otherwise remove these objects from state, or manage them by hand. `--strict`
   refuses such an import, unless you accept the reason `unsupported`.
4. **Okta: check the `status` of OIDC and social identity providers in older
   output.** Output of versions before 0.23.0 can miss it. The next plan then sets
   `ACTIVE`, also for an inactive identity provider. Do not apply that. Set
   `status = "INACTIVE"` yourself, or import again. 0.23.0 wrote an empty value, which
   shows no change in a plan. Set the real value before you change such a resource. A
   new import writes [the real status](docs/okta.md#object-status), and the first plan
   with older state shows it as a change.
5. **Check the time limits of your jobs.** An import that failed at once can now
   wait: up to 5 minutes in total for GitHub, and up to 10 minutes for Google Cloud.
   Okta, IBM Cloud and GitLab have no limit for the whole command, so a large import
   can wait much longer. Cloudflare imports with many zones can take hours. For
   GitHub, `--rate-limit-wait=0` never waits. Google Cloud has no option for this.
6. **Scripts that read the import outcome:** the reason can now be `rate-limit`
   where it was `incomplete-discovery`.
7. **`upgrade-review --detailed-exitcode` in CI:** the command can now exit 3 where
   it exited 0 or 2, because it reports what files alone cannot compare. Add a plan
   for each folder with `--plan`. The JSON report is still version 1, with new
   properties and codes.
8. **`adopt`:** it no longer proposes imports of KMS aliases and EKS Fargate
   profiles. Ask the owners of your clusters if Crossplane, ACK or eksctl manages
   the object. If not, write the `import` block yourself. Moves of both types are
   still proposed.
9. **`adopt` for the new types:** scan again with `--inspect-managers`. Depending on
   the types, the scan also needs `dms:ListTagsForResource`, `eks:DescribeAddon`,
   `eks:DescribeIdentityProviderConfig`, `lambda:ListTags`,
   `route53resolver:ListTagsForResource`, `states:DescribeStateMachine` and
   `states:ListTagsForResource`.

### Replay and recovery

* `terraformer import plan` checks all folders and state objects before it writes
  the first one. If a check refuses one, it writes nothing. Before, it prepared the
  folders one by one, and undid that if a later check failed. Some problems, such as
  a full disk, only show later. If the folders have earlier output, the check reads it
  once more, which takes about 50 ms for 100,000 resources.
* It does not replace output that another command wrote after the replay started.
  Before, only direct imports checked this. Errors name the folder.
* `terraformer plan` finds a `plan.json` that it cannot use before discovery.
  Before, it stopped only after the whole discovery.
* The error for a damaged plan and the one for a plan of another version say what to
  do.
* Terraformer refuses a saved plan if a Kafka ACL filter in it has a credential, or
  if its provider cannot read a filter. Before, the check could miss both.
* An import to GCS that stops before the end of its first upload is undone at once.
  Before, recovery could not finish.
* The guide has [a table of what is checked, and
  when](docs/publication.md#what-is-checked-and-when).

### Retries and cancellation

* **Google Cloud:** reads are repeated up to 7 times after a rate limit, after
  status 500, 502, 503 or 504, and if the connection breaks. The waits end after 2
  minutes for one request and after 10 minutes [for a
  command](docs/gcp.md#throttled-and-failed-requests).
* **GitHub:** imports wait for the limits of REST and GraphQL, and repeat reads
  after status 502, 503 or 504. All owners of a command share one time budget. The
  new option [`--rate-limit-wait`](docs/github.md#rate-limits) sets it, for example
  `1h`.
* If a rate limit of GitHub lasts longer than the budget, the import stops at once
  and says when to run it again. It starts no other service or owner. Owners that it
  already published stay. The exit code is 1, or 8 with `--strict`, which publishes
  nothing.
* **Cloudflare:** discovery stays below 1,200 requests in five minutes, or below
  another limit that Cloudflare names. It reads the settings of four zones at the
  same time. This saves time for up to about 36 zones. With more, the limit decides:
  1,000 zones [take more than two hours](docs/cloudflare.md#many-zones).
* **Okta and IBM Cloud:** imports wait and try again. Before, most services failed
  at the first limit.
* **GitLab:** imports also wait for limits that name a time to wait but no reset
  time, if it is at most 2 minutes. Before, they gave up after a few seconds.
* The outcome says `rate-limit` if one of these services still limits the requests
  after all retries. This also works for Azure, Datadog and New Relic.
* After Ctrl-C, requests and waits for Google Cloud, GitHub, Cloudflare, GitLab and
  Okta end, too. Before, only the command stopped waiting for them.

### AWS inventory and adoption

* The inventory covers 218 types and 814 settings, up from 191 and 752. New are
  settings of Route 53 Resolver, S3 buckets, CloudFront, Lambda and Backup vaults,
  policy tables and prefix lists of transit gateways, RDS proxy target groups and
  SAML providers. The [guides](docs/inventory-capabilities.md) list the permissions
  of each type.
* `adopt` proposes imports for 50 types and moves for 63, up from 44 and 48. All new
  ones need a scan with `--inspect-managers`:
  * **Imports and moves:** Lambda event source mappings, Step Functions state
    machines, RDS proxies and their endpoints, DMS subnet groups, and firewall
    domain lists, firewall rule groups and query log configurations of Route 53
    Resolver.
  * **Moves only:** EKS add-ons and identity provider configurations, Redshift
    clusters, and DocumentDB and Neptune clusters and instances.
* Imports of KMS aliases and Fargate profiles are withheld, because at least two
  common tools can manage them without a sign. [The guide](docs/adoption.md) has the
  rule for each type.
* 327 imported types have a provider test that plans no change, up from 304. New
  are, for example, IAM Identity Center, Organizations and Route 53 DNSSEC.

### Check an upgrade

* [`upgrade-review`](docs/upgrade-review.md) now also reports changed values,
  another provider or `provider` block, several old resources for one object, and
  changed IDs in state and in `import` blocks. It follows `moved` blocks through
  modules, other types and several steps.
* It marks a changed or removed argument if the provider replaced the object in a
  test of such a change. The list has 1,651 resource types. A binary for one
  provider knows only its own types, and `terraformer-review` knows all.
* What files alone cannot compare is a list of its own, for example a value from a
  variable. The report also says how many old resources your plans cover. It still
  has no values, IDs or addresses.
* It recognizes scripted New Relic monitors that 0.22.0 wrote with the wrong type,
  and matches Kubernetes manifests, whose state has no ID.
* The tests with output of released versions now include New Relic, AWS
  Organizations, Glue, Kubernetes manifests and Cloudflare filters.

### Generated files and state checks

* The offline check now plans 1,783 of 2,033 resource types with the real provider
  plugins, up from 1,322. 1,739 of them show no change. The other 44 can show one,
  in most cases a default of the provider instead of an empty value. The
  [matrix](tests/providers/matrix.json) names each of them, and the cause for each
  type without a plan.
* Imports write about 130 more empty arguments that a provider would otherwise
  replace by its default. Examples are the termination message path of Kubernetes
  containers, the activation policy of Cloud SQL and the security headers of
  Keycloak realms.
* **Okta:** identity providers, event hooks and group rules keep an inactive status,
  also if the provider does not read it. Before, the output then had an empty
  status. If the status is unknown, the object is left out, because the provider
  could activate it.
* **Keycloak:** a realm without a known SSL policy is left out, because the default
  of the provider can be weaker. Its other objects are still imported.
* Six more Octopus Deploy types have a provider test that plans no change, for
  example projects and lifecycles.

### Sizes and memory

* `assess` needs about half the memory for JSON and Markdown and is faster, if you
  name no earlier review. With 200,000 resources on each side, JSON needs 630
  instead of 1,212 MiB and 5 instead of 9 seconds. HTML needs about a fifth less
  memory.
* The Linux binary for DigitalOcean shrinks from 23.2 to 22.8 MiB. The binaries for
  AWS, for all providers and for `terraformer-review` keep about the same size.

### Removed

* The proposals of `adopt` to import `aws_kms_alias` and `aws_eks_fargate_profile`.

### Known limits

* Nothing of this ran against a live account. The tests use synthetic services, so
  they do not prove how a real service limits requests or what it returns.
* The waits cover discovery. After that, the provider plugin reads each object by
  its own rules. The GitHub plugin can wait up to an hour, and `--rate-limit-wait`
  does not change that. Terraformer does not know the requests of other tools that
  use the same user.
* Interrupts do not end the waits for Azure and New Relic, and for most IBM Cloud
  services. The command itself still stops after about a second.
* A saved plan does not know its age. An older plan can replace newer output of the
  same scope, unless another check stops it.
* If the process is killed during the first upload of a state to GCS, nobody can
  tell if the upload arrives. `recover` then [stops and says
  so](docs/publication.md#a-first-upload-without-an-answer).
* An offline plan does not show if a service refuses an empty value in a later
  update. For 67 more types, the plan needs values that only discovery knows, so
  they do not count as planned.
* `upgrade-review` compares the two configurations, not the live objects. An
  argument without a mark can still replace an object. Only a plan can tell.
* `adopt` matches RDS proxies and their endpoints by name. Compare the ARN yourself.
  The classic Crossplane provider leaves no tag on state machines, so check this
  yourself, too.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/v0.23.0...main

## 0.23.0 — 2026-12-31

**Filters could hide objects without a message.** In AWS, Fastly, Cloudflare and
Datadog, a filter for one service could empty another one. For some providers, a
filter with the full type name filtered nothing. Both are fixed. If you import
with filters, import again into a new directory and compare the output.

This release also helps you upgrade and recover safely. A new offline command
shows what a newer Terraformer version would change. Imports say exactly what
they published, and generated state is checked against real provider plans for
many more resource types.

### Filters select what they say

* `--resources=vpc,ebs --filter=vpc=ID` no longer leaves out the volumes. The same
  mistake is fixed for more AWS services, Fastly, Cloudflare Zero Trust devices
  and Datadog powerpacks.
* Every provider accepts the full type name, such as `tencentcloud_vpc=ID`. Some
  ignored such a filter and imported everything.
* You can select a child and an unrelated parent together, for example in Tencent
  Cloud, NS1 zones, IBM load balancers, SQS and AppSync. Before, the child was
  lost. In Heroku apps, IBM load balancers, NS1 zones and Tencent Cloud, a child
  type without its own filter follows the ID filter of its parent. In most AWS
  services, a filter for one type still leaves out the other types of that
  service.
* Repeated ID filters for one type must all match. A tag filter with `*` or `?`
  matches these characters literally.
* With `--team`, a Heroku app filter selects only among the apps of that team, by
  ID or name.
* A Kafka ACL filter can contain a semicolon.

### Check an upgrade before you use new output

* [`upgrade-review`](docs/upgrade-review.md) compares the output of two versions
  offline. It lists objects that are missing now, new and changed addresses,
  objects with several owners and retired types. For five AWS types it also lists
  arguments that the provider rejects or that can replace a healthy resource.
* Add one plan per folder with `--plan`. The report separates what a plan shows
  from what the files only suggest, and says when they do not cover everything.
  It has no addresses, IDs or values, and never approves an apply.
* It is tested with output that the released 0.21.0 and 0.22.0 wrote for some
  services of AWS, Cloudflare, Heroku, Kubernetes, Opal and Vultr.
  `terraformer-review` has the command, too.

### Imports say what they published

* If an import of several regions or projects fails, the error lists each one that
  it reached as published, withheld, failed or needs-recovery. The import outcome
  has the same `output.status`.
* Terraformer finds interrupted output, folders that it cannot write to and an
  existing report file before discovery starts. It does not replace output that
  another import wrote in the meantime. `terraformer import plan` does not check
  this.
* After an interruption, the error has the complete `recover` command. [What each
  backend can and cannot guarantee](docs/publication.md) is documented.
* Ctrl-C stops discovery within about a second. If a provider plugin crashes, the
  report names the resources that were not read.

### Plans without surprises

* Imports write an empty value where the provider would set its default instead,
  for example the comment of a Route 53 zone. Before, the next plan changed or
  replaced such objects. This applies to provider versions that were tested and to
  later patches of them. It leaves out 62 arguments, for which an empty value could
  break a later update: a service could refuse it, such as an empty path of an IAM
  group, or the provider itself could fail or send something else. The first plan
  can show the default of the provider for them.
* A saved plan remembers its provider version. `terraformer import plan` stops if
  another minor version or an earlier patch of the provider is installed or
  locked, or if it cannot tell which plugin Terraform would use.
* Azure virtual machines, Keycloak LDAP federations and Glue jobs no longer get
  values that their provider refuses. Athena queries and several AWS policies
  keep their exact text.
* **Tencent Cloud:** GAAP certificates are no longer imported, because the provider
  cannot read their content. An import left it empty, and filling it in would have
  replaced the live certificate. CDN domains are skipped if they verify clients or
  have a certificate that the provider cannot read.
* **Myra Security:** settings contain only what a domain or subdomain stores
  itself. Unset switches were written as `false`, which would have ended the
  inheritance from the parent.
* A plan no longer shows an update for the credentials that Terraformer removes
  from Heroku apps, Heroku add-ons and DigitalOcean Kubernetes clusters.
* An offline check now plans 1,322 of 2,033 resource types with the real
  provider plugins. 1,299 of these plans show no change. The other 23 can replace
  an empty value by the default of the provider. The plans do not cover every
  block. The tests with synthetic services come on top. A
  [matrix](tests/providers/matrix.json) gives a reason for every type that the
  check does not plan.

### AWS

* Plans accept imported HTTPS listeners of Application Load Balancers again. The
  output had `ignore_client_certificate_expiry` although the mode of mutual TLS
  was not `verify`, which the provider refuses.
* `adopt` proposes imports for 44 types and moves for 48, up from 12 and 13. Most
  need a scan with `--inspect-managers`, which reads CloudFormation stacks and
  missing tags. It needs [a few more permissions](docs/inventory.md), such as
  `events:DescribeRule`. Every withheld type has a [reason](docs/adoption.md).
* `adopt` proposes nothing for an RDS cluster, instance or parameter group that a
  state already holds as a DocumentDB or Neptune type.
* `import aws` no longer fails for types without an ID in the provider. One AWS
  Backup restore testing plan was enough to stop it. This also applied to
  CloudWatch log deliveries, Notifications settings and Rekognition stream
  processors.
* The inventory covers 191 types and 752 settings, up from 169 and 595.
* 304 imported types have a provider test that plans no change, up from 261.
* `aws_ec2_fleet` can be imported. CloudFront functions no longer plan to publish
  their development stage. Glue tables leave out `partition_index`, which could
  replace the table.

### Follow a migration over months

* List older private reviews under `history`, or repeat `migration-diff --before`,
  to see which findings are new, recurring, returned, solved or unverified.
  Missing or old evidence never counts as solved.
* `assess` lists what must hold before the source can be retired, and what no scan
  can show. The offline HTML page has searchable findings and history.

### Other providers

* **Cloudflare:** zone settings no longer use the endpoint that Cloudflare ends on
  March 31, 2027. The `settings` service now sends 33 requests for each zone,
  so many zones take longer.
* **Google:** without a region in `--regions`, whose default is `global`, regional
  services are reported as not read. Before, they looked empty or stopped the
  import.
* **New Relic:** scripted monitors are imported with the right type. A monitor
  that uses a private location or whose script holds a recognized credential is
  skipped.
* **Azure:** Synapse managed private endpoints can be imported. Workspaces with a
  managed network need firewall access and a Synapse role that can read these
  endpoints. AzureAD discovery follows `ARM_ENVIRONMENT`.
* **Datadog:** imports wait and retry when Datadog limits the request rate. Users
  without a role are imported, too. Before, they were missing. Only
  `service_account` imports service accounts. `downtime` reports canceled
  downtimes as deleted, not as missing.
* **Google:** Cloud Functions of both generations keep an on-deploy update policy.
  Before, a plan removed it.
* **IBM Cloud:** `ibm_is_instance_group` reads the region in `--region`. Before, it
  always read `us-south`. `ibm_kp` reads the selected region only, too. Public
  images are left out. Discovery uses the same endpoint variables as the provider.
  CIS global load balancers that are not proxied keep their `ttl`. Without it, the
  next apply set 60 seconds.
* **DigitalOcean:** certificates are imported by name. Before, one certificate
  stopped the import. Certificates that share a name are skipped.
* **Heroku:** with `--team`, certificates that Heroku manages are left out.
* **Auth0:** the global application is left out.
* ID filters accept import IDs, such as `ACCOUNT/ID`, and more full type names.

### Smaller binaries

* The Linux binary with all providers shrinks from 175 to 166 MiB and AWS from 84
  to 81 MiB. The offline review binary is about 0.3 MiB smaller, although it has a
  new command.

### Removed

* `ARM_ENVIRONMENT=german`. Microsoft closed Azure Germany in 2021. Use `public`
  for the German regions of global Azure.

### Upgrading from 0.22.0

1. If you import with `--filter`, import again into a new directory. The new
   output can have more objects, or fewer, because filters now select exactly
   what they say.
2. Run `terraformer upgrade-review` on your old and new output.
3. **Do not apply a plan that destroys objects missing from a new import.** Now
   left out: Tencent Cloud GAAP certificates and some CDN domains, New Relic
   monitors with a private location or a recognized credential in the script, the
   global Auth0 application, public IBM images, certificates that Heroku manages,
   and Datadog service accounts as `datadog_user`. Remove them from state, or
   manage them by hand.
4. **Tencent Cloud GAAP certificates:** do not fill in the empty `content` of older
   output, and do not use that file with another state. Both can replace the live
   certificate. Run `terraform state rm` for the address first, then delete its
   block.
5. **Myra Security:** do not apply older output of settings. Import them into a new
   directory. If you manage `myra_ssl_certificate` and `myra_ssl_certificate_key`,
   keep them in your configuration. A new import does not have them, and without
   them the provider deletes the certificate.
6. Import Auth0 applications and IBM images into a new directory. Do the same for
   IBM instance groups if you selected another region than `us-south`: the older
   output has the groups of `us-south`.
7. Regenerated files can differ. They now have empty values, such as
   `comment = ""`, where the provider would otherwise set its own default.
8. Regenerate all saved plans. This version refuses plans of 0.22.0.
9. **Datadog:** select `powerpack` or `powerpack_v2`, not both. `--resources='*'`
   now imports only `powerpack`.
10. In older output, remove `partition_index` from Glue tables and
    `ignore_client_certificate_expiry` from listeners unless `mode` is `verify`. In
    IBM CIS global load balancers with `proxied = false`, replace that line with
    the live `ttl` before you apply. Do not add a `ttl` if `proxied` is `true`.
11. **New Relic:** scripted monitors have a new type and ID. Import into a new
    directory and read [the guide](docs/relic.md).
12. **IBM Cloud:** if only `IBMCLOUD_IS_API_ENDPOINT`,
    `IBMCLOUD_IAMPAP_API_ENDPOINT`, `CD_TOOLCHAIN_URL` or `CD_TEKTON_PIPELINE_URL`
    is set, the import stops and names the variable that the provider reads.
13. Google imports with `--strict` that select regional services need a region, for
    example `--regions=global,us-central1`, or `--strict-accept=operator-input`.
14. `adopt` needs a scan with `--inspect-managers` for `aws_secretsmanager_secret`,
    `aws_internet_gateway` and `aws_efs_file_system`. It no longer proposes imports
    of `aws_rds_cluster`, because the first plan can change the cluster.
15. `assess` can give other results: a resource that one new workspace took over in
    the same account needs no pair, and a finished database snapshot no longer
    needs its database.
16. An existing `--report` file stops the command before it starts.
17. AzureAD refuses `ARM_METADATA_HOSTNAME`. Select the cloud with
    `ARM_ENVIRONMENT`.

### Known limits

* The provider tests use synthetic services, not live accounts. They do not prove
  what a real API returns.
* `upgrade-review` does not compare changed values, and it cannot check the ID in
  an `import` block. A plan can.
* `--inspect-managers` checks tags and the CloudFormation stacks of one region. It
  cannot see tools that leave neither. While a stack changes, objects of its types
  are `unknown`.
* The classic Crossplane provider for AWS, and eksctl for some EKS objects, leave
  no tag or stack. `adopt` cannot detect them, so imports of [31 types](docs/adoption.md)
  carry a `manager_unverified` note. Check for these tools yourself.
* The Okta provider does not read the `status` of OIDC and social identity
  providers. An import writes an empty value, also for an inactive one, and
  changes nothing. Do not remove that argument: the provider would then use its
  default `ACTIVE`. Files from earlier versions can lack it, and their plan then
  shows a change to `ACTIVE`.
* Without `--team`, Heroku child filters work only below apps that you select.
* If an assessment has a `previous` review, and any review of that series,
  including the current one, lists a state without a lineage, `assess` cannot
  settle who owns what, and the gates about owners cannot pass. Give the state a
  lineage and start a new history.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/v0.22.0...v0.23.0

## 0.22.0 — 2026-12-28

Imported AWS databases and instances could be replaced by a later plan. That is
fixed, but output from earlier releases needs a change: read [the upgrade
steps](#upgrading-from-0210) before your next plan. A new report shows what an
import left out and why, and a strict mode refuses an incomplete result.

### No more surprise replacements on AWS

* Imported configuration no longer has arguments that AWS changes by itself.
  Before, a Multi-AZ failover made the next plan **destroy and recreate** an
  imported `aws_db_instance` or `aws_dms_replication_instance`. A new step did
  the same to an `aws_emr_cluster`, and a stop, a start, an Elastic IP or a new
  data volume to an `aws_instance`.
* EC2 instances in a VPC now have a valid configuration. Before, Terraform
  rejected it, because it described the first network interface twice.

### Know what an import left out

* [`--report-format outcome`](docs/import-outcome.md) writes counts, reasons and
  required actions for each region and service. It has no names, IDs or values.
* `--strict` checks every region or project first. If one is incomplete, it
  publishes nothing and exits 8.
* `--strict-accept` names skips that you expect, such as `credential`. The import
  is then published and exits 0, but its report still says `complete: false`. It
  never accepts a failed read, a list that was not read, or a missing object that
  you select by ID. The guide has [a table of every result and exit
  code](docs/import-outcome.md).
* The report and `--strict` also cover an object that you select by ID and that
  does not exist.
* An AWS object that is listed twice while its state changes is imported once. It
  no longer counts as left out, unless AWS also says that it is being deleted.
* Many imports no longer leave objects out silently: OpenStack, New Relic, NS1,
  Linode, Vultr, Honeycomb, Azure Data Factory, Google Cloud Build, Cloudflare,
  Keycloak, GitLab and AWS objects that are not ready.

### Safer generated files

* [One set of rules](docs/credentials.md) decides about credentials for imports,
  saved plans and replay. Terraformer refuses a plan that you edited to hold a
  value that an import leaves out.
* Most passwords and keys that a provider computes are no longer written to state.
* The real provider plugins now read and validate generated state and
  configuration of about 2,000 resource types before a release.
* Values that a provider rejects are left out, and empty values that it needs
  are kept.

### Plan a migration

* [`assess`](docs/assurance.md#plan-the-order) proposes an order for what still
  has to move, and lists what holds back retirement of the source. Only verified
  dependencies decide the order. It never says that it is safe to apply or delete.
* `--format html` writes one page with search, filters and a print view. It
  makes no network request.
* AWS inventory covers 169 types, up from 136, and compares 595 settings, up from 480.
* 261 importable AWS types have a provider test that plans no change, up from 238.
* `SPLIT_SG_RULES=standalone` imports each security group rule as its own resource.
* IBM Cloud CIS rulesets are imported. GitLab imports subgroups with
  `--include-subgroups`.

### Smaller and lighter

* The Linux binary with all providers is about 175 MiB instead of 197 MiB. The
  Kubernetes and Helm binaries shrink from about 40 to 25 MiB.
* Replaying 100,000 resources peaks at about 300 MiB instead of 340 MiB, and a
  graph with 1,000,000 nodes at about 640 MiB instead of 730 MiB.

### Removed

* `aws_sagemaker_device_fleet`. AWS ended SageMaker Edge Manager in 2024.

### Upgrading from 0.21.0

1. **AWS: fix output from 0.21.0 or earlier before the next plan.** Remove these
   arguments from it, or import again: `availability_zone` of RDS instances, DMS
   replication instances and Redshift clusters, `step` of EMR clusters, and
   `associate_public_ip_address`, `ebs_block_device` and `host_id` of EC2
   instances. Do not apply a plan that replaces a resource because of them. Read
   [what a rebuilt resource loses](docs/aws.md) without them.
2. **Heroku: check state before you add `config_vars`.** Imports no longer write
   config vars. A configuration without them changes nothing in the live app. But
   if your state lists them and you add only some, Terraform removes the others.
   Read [the Heroku guide](docs/heroku.md#app-config-vars) first.
3. **Do not apply a plan that destroys objects missing from a new import.**
   Remove them from state, or manage them by hand. These can be skipped now:
   * Kubernetes Secrets with data, unless you select them by exact ID
   * AWS DMS certificates with a wallet or private key, MWAA environments with
     credential options, and SSM strings with a private key or a URL password
   * Slack, Teams and private custom endpoints of Logz.io, and Sumo Logic
     streams of Auth0
   * Google Cloud Scheduler jobs, uptime checks, Cloudflare health checks and
     monitors, and Okta event hooks with a credential in a header or URL
   * GitHub webhooks whose URL can hold a token
   * AWS Backup plans that EFS or an organization policy controls
4. **AWS databases:** `docdb` and `neptune` also wrote clusters of other engines
   as `aws_docdb_*` and `aws_neptune_*`. Now each service imports only its own.
   Import `rds`, `docdb` and `neptune` into empty directories. If you keep the
   old output, run `terraform state rm` for each resource of another service,
   then delete its configuration before you apply. Never destroy these
   resources. They are your real databases.
5. Regenerate saved plans. Plans and filters that hold a credential are refused.
6. Objects of one type that share a name get different addresses, usually with a
   suffix from their ID. If the output directory already has one of them under
   its old address, the import stops and explains how to move it. Terraformer
   cannot see state that you copied elsewhere.
7. Expect more resources: Cloud Build triggers, Keycloak mappers, Linode
   StackScripts, Data Factory Data Explorer services and New Relic tags.
8. More imports stop instead of returning part of a list, for example
   Cloudflare lists and OpenStack volumes.
9. Google Cloud Build: name each region for its own triggers, and `global` for
   global ones.
10. New Relic `tags` resources are identified by entity GUID. Update saved filters.
11. Vultr firewall rules that share a number, and OpenStack attachments of a
    shared volume, can get a new address. So can Opal objects that share a name,
    which were numbered by their order.
12. IBM Cloud toolchains are read from `--region`. Converted `ibm_cis_filter` and
    `ibm_cis_rate_limit` objects are imported as rulesets. Reconcile old state,
    or select the old objects by ID.
13. Import again before you compare generated files, because empty and rejected
    values are handled differently.
14. Grant the new read-only AWS permissions in the [AWS guide](docs/aws.md) to
    inventory the new types.
15. `--strict` refuses a GitLab group with subgroups until you set
    `--include-subgroups` to `true` or `false`.
16. `--strict` refuses a filter that a provider ignores, for example
    `gitlab_group=ID` instead of `group=ID`. A regional Cloud Build import with
    `--strict` needs permission to list global triggers.
17. The `assess` JSON report has a new `plan` property.

### Known limits

* A `complete` outcome means that Terraformer knows of nothing it left out. It
  does not prove that the provider's API listed everything.
* A plan does not show CIS rules that someone changed in the IBM Cloud console,
  and your next edit can undo those changes. Editing a ruleset or an entry point
  deletes rules that were added in the console. The import now warns about this.
  Import again directly before you edit rules, and read [the IBM
  guide](docs/ibmcloud.md#cis-rules-and-console-changes).
* Terraformer 0.21.0 refuses an output folder in which 0.22.0 recorded objects
  that share a name. To go back, import into an empty folder.
* Provider behavior is tested against synthetic services with the pinned
  provider versions, not against live accounts.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/v0.21.0...v0.22.0

## 0.21.0 — 2026-12-27

Generated files contain far fewer of the credentials that earlier releases
wrote to them, and imports from more than a dozen providers no longer leave
resources out silently. Read the upgrade steps before you import again.

### Fewer credentials in generated files

* **AWS:** `SecureString` parameters, CloudFront distributions with origin
  header values, Cognito providers with a client secret and AppSync API keys
  are skipped. VPN pre-shared keys and Direct Connect BGP keys are removed.
* **Other providers:** objects whose API returns a real or masked credential
  are skipped, for example in LaunchDarkly, Datadog, Auth0, Mackerel, Logz.io,
  New Relic, Tencent Cloud, Azure Data Factory and IBM Cloud toolchains.
* Selecting a skipped object by exact ID stops the import and shows the reason.
  IBM Cloud toolchain tools are imported instead, with a hash that you must
  replace before Terraform recreates the tool.
* Generated state marks the attributes that the provider declares sensitive.
  An import warns when a known credential argument still reaches
  configuration. See [what can still be written](#known-limits-in-0210).

### Imports are complete, or they fail

* **AWS Organizations** imports one organization. Earlier releases wrote one
  for every account, and removing any of them could delete the organization.
* **Every page** is now read for AWS SES, IoT, StackSets, Budgets and Direct
  Connect, and for Okta, Heroku, PagerDuty, IONOS Cloud, commercetools and
  Tencent Cloud COS. Datadog imports every selected Slack account.
* **Google Cloud** imports GKE clusters of the selected regions only, and stops
  while a selected location is unreachable.
* **Objects that share a name** in different zones, clusters or jurisdictions
  are all kept, in Google Cloud, DigitalOcean, Azure DevOps and Cloudflare R2.
* **Objects you do not manage** are skipped, such as network interfaces of AWS
  services and public Linode images.
* **Okta TOTP factors** no longer plan a replacement.

### Generated configuration that Terraform accepts

* Settings without a value are no longer written as `0` where the provider
  rejects it, for example in Datadog Synthetics, Mackerel, New Relic, IONOS
  Cloud, Google Cloud and Azure. An explicit zero stays.
* Azure Cosmos DB SQL databases and containers import again.
* Terraform can read the imported state of Cloudflare zone settings, CAA records
  and Spectrum applications, and of Kubernetes manifests.
* VPN connections on a virtual private gateway, Azure web apps, storage
  accounts and Redis no longer get conflicting or rejected arguments.

### A small offline review binary

* Releases now include `terraformer-review` for Linux, macOS and Windows. It
  has the commands that read local files, such as `compare`, `adopt` and
  `assess`, but no cloud SDK, network or credential code, and needs less than
  7 MiB. [Install it](docs/review-binary.md#get-it) on a machine that must not
  reach a cloud.
* A download pattern such as `terraformer-*-linux-amd64` also matches it.

### Review and assess

* [`assess`](docs/assurance.md) names the key, line and fix for a manifest
  error, explains each evidence gap and marks decisions that expire soon. The
  manifest and the report have [JSON Schemas](docs/schemas/).
* The guide has six tested GitHub Actions workflows.
* AWS inventory covers 136 types, up from 121. New types include Lambda event
  sources, CloudFront distributions, cache and option groups and DHCP options.
  Comparison covers 480 settings, up from 418.
* 238 importable AWS types have a provider test that plans no change in
  Terraform and OpenTofu, up from 233.

### Smaller and lighter

* The Linux binary with all providers is about 197 MiB instead of 332 MiB.
* Replaying 100,000 resources peaks at about 340 MiB instead of 445 MiB. This
  does not change the generated files.
* Assessing 100,000 resources uses 16 to 40% less memory.
* `terraformer version` starts in 25 ms instead of 30 ms and needs 108 MiB
  instead of 134 MiB on the Linux test machine.

### Removed

* `cloudflare_filter`, `cloudflare_firewall_rule` and `cloudflare_rate_limit`.
  Cloudflare ended these APIs on June 15, 2025. Use `cloudflare_ruleset`.

### Upgrading from 0.20.0

1. **Rotate exposed credentials.** Treat output, state and saved plans of
   earlier imports as sensitive.
2. **Recover AWS Organizations state** with the [steps in the AWS
   guide](docs/aws.md#recover-organization-state) if it has more than one
   `aws_organizations_organization`. Apply nothing before that.
3. **Do not apply a plan that destroys objects missing from a new import.**
   They may be skipped now. Remove them from state, or manage them by hand.
4. Expect more resources from providers whose lists were cut off.
5. Okta app sign-on policies, authenticators and factors get new, stable addresses once.
   Objects that share a name can also get new addresses. Use
   `terraform state mv` when you merge into existing state.
6. Grant the new AWS permissions: `organizations:DescribeOrganization`,
   `workspaces:DescribeWorkspaceDirectories` and, for unfiltered
   `vpc_endpoint_service` imports,
   `ec2:DescribeVpcEndpointConnectionNotifications` and
   `ec2:DescribeVpcEndpoints`.
7. Collect both AWS inventories again before you compare them, and regenerate
   saved plans.
8. Import Cloudflare zone settings, CAA records, Spectrum applications and
   Kubernetes manifests again if an earlier release generated their state.

### Known limits in 0.21.0

* **State can still contain secrets.** Terraformer does not warn about
  passwords and keys that a provider computes, for example
  `aws_cognito_user_pool_client.client_secret`, the passwords and URIs of
  `digitalocean_database_*`, `okta_app_oauth.client_secret`,
  `launchdarkly_environment.api_key` and `ionoscloud_s3_key.secret_key`.
* **Configuration can still contain secrets, with a warning:**
  * the data of `kubernetes_secret_v1` and `kubernetes_secret_v1_data`
  * `heroku_app.config_vars`
  * plain text variables of `cloudflare_pages_project`
  * Slack, Microsoft Teams and custom headers of `logzio_endpoint`
  * the Sumo Logic address of `auth0_log_stream`
  * the values of `aws_ssm_parameter` of type `String` and `StringList`
  * `aws_glue_connection` properties without a known credential name
  * URLs of GitHub webhooks with a token that Terraformer does not recognize
  * free text of AWS AppConfig, MWAA, DMS wallets and maintenance window tasks
* **Without a warning:** AWS Lambda environment variables, API Gateway mapping
  templates and EventBridge target input, GitHub Actions variables, Fastly VCL
  and dictionaries, Google Cloud Run metadata, and fields inside
  `kubernetes_manifest`. Review generated files before you share them.
* A plan that you edited, or that an older source build wrote, is checked for
  credentials in AWS only. Generate a new plan instead.
* Inventories of Lambda aliases and function URLs are always `incomplete`,
  because reading every function would also return environment variables.
* Provider behavior is tested against synthetic services with the pinned
  provider versions, not against live accounts.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/v0.20.0...v0.21.0

## 0.20.0 — 2026-12-26

Check a planned migration in CI with one offline command, and get usable
answers for more AWS resources. This release also fixes imports that planned
to change or replace healthy resources.

### Assess a migration in CI

* [`terraformer assess`](docs/assurance.md) reads one manifest of inventories,
  states, mappings and decisions, and prints a redacted JSON or Markdown
  verdict. It needs no credentials or network.
* Readiness and change are separate. An unchanged migration that is still
  blocked stays `blocked`.
* Choose what fails the job with `--fail-on`, for example `new-blockers` or
  `ownership-conflicts`. Exit 7 means a requested gate failed or could not
  be evaluated. Exit 1 means the command failed. Exit 0 means the requested
  gates passed or none were requested; it does not mean the migration is safe.
* [Walkthroughs](docs/migration-walkthroughs.md) rehearse network, database,
  S3, DNS, event, interrupted and dual-running migrations.

### Know more about AWS resources

* All 121 discovery types can match Terraform state, including SQS queues,
  EventBridge rules, scaling policies, target attachments and endpoint
  permissions.
* Comparison covers 418 settings, up from 288. Of the 121 inventory types,
  115 have no-change plan tests.
* 233 importable AWS types now have a real provider test that plans no change
  in Terraform and OpenTofu, up from 207.
* [Adoption](docs/adoption.md) can propose imports for 12 types and moves for
  13. It withholds them for objects that another controller manages. A
  `manager_unverified` note means that discovery could not rule out another
  manager, so check first.

### Fixed imports

* **OpenSearch outbound connections:** the first plan no longer destroys and
  recreates them.
* **AWS Backup, DMS serverless, EFS replicas, launch templates, ECS capacity
  providers and Route 53 health checks:** the tested configurations no longer
  plan changes. If a launch template's accelerator limit is ambiguous,
  discovery checks the exact version with `ec2:DescribeLaunchTemplateVersions`.
  An explicit zero maximum still excludes accelerators. Terraformer skips
  unrestricted accelerator blocks and zero memory or vCPU minima that the
  provider cannot represent. Selecting such a template by exact ID fails.
* **Route 53:** TXT records with SPF macros such as `%{i}` no longer stop the import.
* **New Relic:** discovery reads the region set by `--region` or
  `NEW_RELIC_REGION`. It always read US before.
* **IBM Cloud:** 0.19.0 could silently omit later pages of IAM, VPC, Transit
  Gateway, Private DNS and CIS lists, and skip endpoint gateways. Imports now
  stop on repeated cursors and detectable gaps. Resources with colliding
  names, including endpoint gateways, their IPs and address prefixes, can
  now have ID-qualified Terraform addresses.

### Faster and smaller

* In a [controlled comparison](https://github.com/chenrui333/terraformer/actions/runs/51926442910)
  with 0.19.0, fresh replay of 100,000 resources used 445 MiB instead of
  595 MiB and took 2.50 seconds instead of 3.07. Replay output was byte-identical.
* A graph of 1,000,000 dense observations peaks at 839 MiB instead of 1,299 MiB.
* `terraformer version` took 41 ms instead of 60 ms in the full binary.
* The Linux amd64 binaries are 332 MiB for all providers and 21.8 MiB for
  New Relic alone.

### Upgrading from 0.19.0

1. Regenerate saved plans in a new directory. A plan only runs with the
   version that made it.
2. Collect both AWS inventories again before you compare them. Settings that
   AWS reports as unset are now recorded as `(not set)`. Older snapshots lack
   the new settings, so those types report `insufficient_discovery`.
3. Check ownership again. Objects with a controller's tags are now external
   and need an explicit mapping.
4. Upgrade private review readers before writers. 0.19.0 rejects new fields
   such as `claims`. Older reviews may lack evidence needed to evaluate
   a gate. Keep identity-bearing reports private and within 512 MiB. If a
   review exceeds this limit, reduce its scope rather than changing the
   inventory format. Split reviews cannot establish cross-scope ownership.
5. Regenerate IBM Cloud imports in a fresh directory. Compare IDs and
   addresses with existing state and review the plan for newly discovered
   resources or replacements before making any change.
6. If `NEW_RELIC_REGION` is set to `EU`, imports now read EU. Unknown regions
   stop the import.

To roll back, reinstall 0.19.0 and use its saved plans and private reviews,
not files produced by 0.20.0. Preserve both sets separately. Reverting the
binary does not undo changes already made to infrastructure or state.

### Known limits

* Generated New Relic configuration does not record the region. Keep the
  variable set when you run Terraform.
* The review-only binary is not part of this release's downloads. [Build it
  from source](docs/review-binary.md).
* A clean assessment covers only the evidence you supply. It never authorizes
  an apply or a deletion.

### Known issues

These also affect 0.19.0 and earlier. Fixes are planned for the next release.

* **Secrets in generated files:** AWS imports write some secrets in plain text
  to configuration, state and saved plans: decrypted `SecureString` values
  (`ssm`), origin custom header values (`cloudfront`) and tunnel pre-shared
  keys (`vpn_connection`). Exclude these services if they hold secrets. Other
  providers can also return credentials, so treat all generated output as
  sensitive. If you shared affected output, rotate the values.
* **AWS Organizations:** `organization` writes one
  `aws_organizations_organization` for each member account. Do not apply a plan
  that removes one of them, because it can delete the organization.
* **Incomplete lists:** these imports can miss resources without a warning:
  * AWS SES, IoT, CloudFormation stack sets, Budgets and Direct Connect
    connections after the first page
  * Okta app sign-on policies, their rules and authorization server scopes
    after the first page
  * Heroku teams, pipelines and apps beyond the API's page limit
  * Google Cloud Functions, Redis and GKE while a location is unreachable
* **Okta TOTP factors:** the first plan after an import can replace the factor.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/v0.19.0...v0.20.0

## 0.19.0 — 2026-12-26

Check who owns each resource on both sides of a migration, record what you
intend to keep, and compare one review with the next. All review commands run
offline on files you supply. They never change state or infrastructure.

### Review both sides of a move

* [Migration review](docs/migration-review.md) now accepts destination states,
  workspace mappings and dependency context. Use `--destination-state` for each
  independently backed-up destination workspace. Number bindings separately
  on each side. Never supply the same state or a backup as another owner.
* Record retained or excluded resources with `--policy`. Decisions remain
  visible alongside conflicts, incomplete discovery and unexpected changes.
  `migration-diff` compares successive private, identity-bearing reviews.
  Exit 0 means no detected change, not that the migration is safe.
* Trace [dependency paths](docs/relationships.md), shared prerequisites and
  unresolved references. Use the optional [offline HTML viewer](docs/migration-html.md)
  for large reviews or build the SDK-free CLI with
  `go build -o terraformer-review ./cmd/review`. Neither requires cloud access.
  The review-only binary cannot discover, import, publish or recover state.
  It is built from source; release downloads are unchanged.

### Upgrading from 0.18.0

Existing `migration-review`, `graph`, `adopt` and `compare` flags, defaults and
exit-code meanings are unchanged. Results can still differ on the same input:
more types now match state, and ambiguous evidence is withheld more often.
Rerun your reviews instead of comparing them with 0.18.0 output.

To review both sides, add the destination state and binding, then keep each
private review for comparison:

```sh
(
  umask 077
  set -C # Fail if review-2.json exists; its old permissions would be kept.
  terraformer migration-review --source east.json --destination west.json \
    --mapping pairs.json --state east.tfstate --bind 1:aws:111111111111:us-east-1 \
    --destination-state west.tfstate --destination-bind 1:aws:222222222222:us-west-2 \
    --show-identities --format json > review-2.json &&
  terraformer migration-diff --before review-1.json --after review-2.json \
    --detailed-exitcode
)
```

Create `review-1.json` the same way from an earlier pair of snapshots, using a
new file each time.
`migration-diff` rejects redacted reviews because it cannot join them safely.

### Upgrade and evidence boundaries

* The [AWS capability matrix](docs/inventory-capabilities.md) covers 121
  discovery types, 116 state identity contracts and 288 comparison fields.
  Matching is not import eligibility. Only nine types allow reviewed import
  proposals and ten allow same-state moves, subject to [ownership checks](docs/adoption.md).
* Recheck previously unmatched state, especially IAM attachments, transit
  routes and Route 53 records. Filtered collections can confirm a match
  without proving absence. Keep existing states intact and review proposed
  changes in a separate configuration.
* Snapshot versions 1 and 2 remain readable. Regenerate malformed or ambiguous
  input instead of assigning defaults. Inventory and mapping inputs are limited
  to 512 MiB each. Supply version 2 inventories to track collection times and
  global partition evidence. Source-only migration reviews retain report v1;
  destination evidence or policy selects report v2.
* Large graphs and saved plans now stream JSON. Treat interrupted output as
  incomplete. Keep private reports, states and decision files out of shared logs.

### Known limits

* Five discovery types cannot be matched to state: SQS queues, EventBridge
  rules, Auto Scaling policies, target group attachments and endpoint service
  permissions. State for these types counts as unsupported, not absent.
* Timestamps in snapshots are claims from the collecting machine. A review
  cannot establish live traffic, replication health or safe deletion.
* Peak memory for a 100,000-resource replay is about the same as in 0.18.0.
  Streaming mainly helps larger saved plans and graph output.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/v0.18.0...v0.19.0

## 0.18.0 — 2026-12-25

Review an infrastructure move before changing state. Trace dependencies,
check which source workspaces own each resource, and compare the destination
with a reviewed mapping. These checks run offline on files you supply.

### Review a migration offline

* [Migration review](docs/migration-review.md) joins source state, destination
  differences and dependencies. Review the reasons, not only the exit code.
  A clean report covers the supplied evidence only. It never authorizes a
  migration or deletion.
* [Graph](docs/relationships.md) follows dependencies and dependents across
  snapshots. Inspect shared prerequisites, unresolved targets and cycles
  as JSON or Graphviz DOT. [Kubernetes correlation](docs/kubernetes.md)
  accepts a local list and an explicit cluster ARN; verify the list's
  origin before relying on it.
* [AWS discovery](docs/inventory.md) covers 84 types across networking, load balancing,
  EKS, compute, databases, storage and identity metadata. Check the
  [capability matrix](docs/inventory-capabilities.md) before assuming a
  discovery type supports state matching or an import proposal.
  `--snapshot-version 2` adds partition and collection provenance.
  Version 1 is still the default. Rescan legacy global inventories before
  joining them with version 2, and rescan shared resources if their owner
  account is missing.

### Upgrading from 0.17.0

Keep the original snapshots and back up each state. Collect new inventories
in separate files, checking the exit status and collection coverage before
using them. Match the first `--state` to `state: 1` in `--workspaces`,
the second to `state: 2`, and so on, regardless of the order of entries
in the mapping file. Run a separate adoption review for destination
state: `migration-review` checks source ownership only.

```sh
terraformer graph --inventory source.json --format dot
terraformer migration-review --source source.json --destination destination.json \
  --mapping pairs.json --state network.tfstate --state app.tfstate \
  --workspaces workspaces.json --format json --detailed-exitcode
```

Use distinct, explicitly mapped replacements. A second observation of the
same object is not a replacement. Treat detailed exit 3 as incomplete
evidence, not proof of absence. Lambda and some DMS observations are
intentionally incomplete to avoid reading sensitive configuration.

### Compatibility notes

* [Adoption](docs/adoption.md) validates workspace lineage and provider
  bindings. Backups are not independent owners. Use a reviewed mapping for
  mixed accounts and regions. A tainted or deposed owner can now yield
  detailed exit 6 even without an explicit target.
* [Comparison](docs/comparison.md) requires explicit mappings for external
  and unknown owners even in the same scope. Comparing default resources
  can therefore report ambiguity instead of agreement. Missing observations
  do not count as expected differences.
  IAM trust comparison uses the full principal ARN; a derived graph link
  does not require a second scan of the trusted account.
* Incomplete Kubernetes lists, duplicate identity fields and missing
  namespaces on known namespaced kinds are rejected. Preserve the original
  inputs and collect the missing metadata rather than assigning defaults.
* The read-only commands do not replace `import` or mutate remote state.
  Continue using a standard build for GCS publication and recovery.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/v0.17.0...v0.18.0

## 0.17.0 — 2026-12-25

Review infrastructure before importing it. Capture a read-only inventory,
check which objects already appear in your state files, and compare two
environments without accessing a remote backend.

### Inventory and adoption

* [Inventory](docs/inventory.md) reads selected AWS resource identities and
  relationships without generating managed configuration or state. The
  [Kubernetes report](docs/kubernetes.md) reads a local object list and
  distinguishes controller evidence from labels and other hints.
* [Adopt](docs/adoption.md) compares AWS inventory with local Terraform and
  OpenTofu state snapshots. Import and move suggestions require explicit
  targets. [Compare](docs/comparison.md) checks two snapshots against reviewed
  mappings. Neither command applies changes or writes state. A failed or
  incomplete scan never establishes absence.

[Try the offline walkthrough](docs/getting-started.md) or start with one
region. Protect these files: resource IDs, network ranges and trust
relationships can be sensitive.

```sh
(
  umask 077
  set -C  # Do not truncate a previous snapshot.
  terraformer inventory aws --profile audit --region us-east-1 --types aws_vpc,aws_subnet > candidate.json &&
    terraformer adopt --inventory candidate.json --state network.tfstate &&
    terraformer compare source.json destination.json --mapping pairs.json --json
)
```

* AWS inventory covers VPCs, subnets, security groups, IAM roles (scan
  separately with `--region global`), RDS instances and RDS clusters.
  Remove endpoint overrides and use one verified session per scan. Keep
  global snapshots from different AWS partitions separate.
* A clean report covers only the supplied states, selected types and
  observed fields. It does not prove that an object is unused or safe to
  delete. Discard partial output on failure. Use `--detailed-exitcode` to
  distinguish drift, incomplete observations and ambiguous ownership in
  automation; default exit codes are unchanged.

### Before replacing existing output

Back up state and configuration. Generate into a separate destination and
compare remote identities, not just Terraform addresses. Keep one owner per
object. If another controller owns an object, remove its old state binding
without destroying it and retire its configuration before planning. Do not
remove bindings just because a scan omitted something.

* [AWS](docs/aws.md): check controller-managed load balancers and targets,
  service-managed scaling hooks, transit gateway accepters, requester-side
  VPC peerings and global databases and caches outside their primary region.
  Uniform account-level S3 public access flags may come from Organizations;
  keep existing management until ownership is verified.
* Remove filters for retired Chime SDK Voice Analytics domains and GitHub
  Projects (classic). Projects V2 boards are not a state migration target.
  Regenerate affected saved plans. Do not combine GitHub `organization`
  with its individual membership or block services. Explicitly select
  organization Actions policies by ID to take ownership of those settings.
* Review [Kubernetes](docs/kubernetes.md) and Helm controller ownership before
  adoption. Argo CD tracking, owner references and managed fields can keep
  objects out of a fresh import.
* [Cloudflare](docs/cloudflare.md) zone discovery respects the selected
  account. [GitHub](docs/github.md) environment variables require explicit
  selection; their values can appear in generated files.
* The optional infrastructure and cluster builds are local-output only.
  Use a standard binary for GCS publication or recovery. The public release
  matrix is unchanged.
  `go run ./build -profile infra -aws-core` also restricts AWS imports:
  select services explicitly or use the full catalog for wildcard imports
  and plans requiring additional services.
* Recovery verifies retained backups before rolling back other destinations.
  If validation fails, stop writers and preserve the output, journal and
  backups together. Do not delete lock directories to force a retry.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/v0.16.0...v0.17.0

## 0.16.0 — 2026-12-22

`0.16.0` checks far more imports against real provider plans, and fixes many
cases where an import left something out or claimed something it did not own.
Because of those fixes, new output can contain more or fewer resources than
earlier output. Do not apply it over existing state without comparing them.

### Before you upgrade

1. Back up state, saved plans, generated configuration and remote object
   generations. Keep your current Terraformer binary: plans saved by another
   version are not replayed.
2. Import into a fresh directory or bucket prefix, and compare the resource
   inventory with your existing state.
3. The fresh import has its own state, so every object is now in two states.
   Keep one state for each object, including unchanged ones, and never apply
   from both. Use `terraform state mv` (or `tofu state mv`) only when the
   address changed but the object and its ID did not.
4. To stop managing a resource **without destroying it**, remove it from state
   first, then delete its configuration. Do both before the next plan or
   apply: deleting only the configuration plans to destroy the object, and
   removing it only from state plans to create it again.
5. Apply only after Terraform or OpenTofu shows the plan you expect.

### Breaking changes

* **AWS main route tables:** `aws_main_route_table_association` is no longer
  imported, and saved plans that contain it are rejected. AWS does not report
  the original main route table, so destroying this resource cannot restore
  it. Remove existing ones from state without destroying them, for example
  `terraform state rm 'aws_main_route_table_association.example'`, then delete
  their configuration before the next apply. Ordinary
  `aws_route_table_association` resources are unaffected.
* **PAN-OS v1:** output and saved plans are now bound to one device. Output
  from v0.15.1 or earlier has no such binding, so importing into it is
  refused. Back it up, import into a fresh directory, and compare
  configuration and state before you replace it. A `--vsys` that the firewall
  does not list is now an error.
* **PAN-OS v2:** remains opt-in with `--panos-v2`, and still requires a fresh
  import into its own workspace. Do not reuse v1 state or saved plans, and do
  not manage one object from both. `--resources='*'` now selects every
  supported group at the chosen location, not only addresses. A name or ID
  filter that matches nothing importable now fails. See
  [PAN-OS](docs/panos.md).
* **GitHub:** output and saved plans are now bound to the verified organization
  or user ID. Importing into output from v0.15.1 or earlier is refused, and
  older saved plans must be regenerated. Import into a fresh directory and
  reconcile state. `--owner` must be an organization, except when importing
  only `user_ssh_keys`.
* **Failed reads stop the import.** Many importers treated a denied or
  incomplete read as "nothing there" and silently dropped resources. These
  reads now fail and leave existing output unchanged. Credentials that worked
  before may need more read permissions:
  * AWS: `dynamodb` needs `application-autoscaling:DescribeScalableTargets` for
    provisioned tables. `alb` needs `ecs:ListClusters`, `ecs:ListServices`,
    `ecs:DescribeServices` and `autoscaling:DescribeAutoScalingGroups` when it
    imports target attachments. `eip` needs `ec2:DescribeNetworkInterfaces`.
    `msk` needs `kafka:ListScramSecrets`. See [AWS](docs/aws.md) for the rest.
  * Others: Azure resource groups, Cloudflare, Heroku log drains, Kafka
    (`Describe` and `DescribeConfigs` on every imported topic), PAN-OS v1,
    GitHub (GraphQL reads, and admin access to confirm that a repository has no
    branch protection) and LaunchDarkly access tokens (an Admin token, unless
    you select your own tokens by ID).

  Grant the permission, or leave the service out of `--resources`. Features
  that an account or plan does not have are still skipped; selecting one with
  a filter usually makes the import fail instead.
* **Vault:** imports refuse `VAULT_AGENT_ADDR`, `VAULT_SRV_LOOKUP` and
  `TERRAFORM_VAULT_NAMESPACE_IMPORT`. Unset them, and use `VAULT_ADDR` and
  `VAULT_NAMESPACE`.
* **Cloudflare:** with `CLOUDFLARE_ACCOUNT_ID` set, `access` and `workers` read
  only that account's zones.
* **Datadog:** `--resources='*'` imports `dashboard`, `monitor` and
  `downtime_schedule`, not their JSON, v2 or legacy alternatives. Selecting
  both `downtime` and `downtime_schedule` is rejected.

### Ownership changes to check

These objects no longer appear in new output, because something else owns them
or because Terraform cannot manage them safely. If your state contains any,
follow step 4 above.

* **AWS load balancing and network:** targets registered by ECS or Auto
  Scaling, service-managed Elastic IPs and VPC endpoints, and network objects
  owned by another account.
* **AWS data:** ElastiCache replication group members, auto-registered RDS
  proxy targets, automated and AWS Backup snapshots, members of Multi-AZ DB
  clusters, and option groups with a masked setting. `rds` no longer returns
  most DocumentDB and Neptune objects; use `docdb` and `neptune`. `es` no
  longer returns OpenSearch domains; use `opensearch`.
* **AWS security:** imported ACM certificates; replica KMS keys, keys with
  imported material and keys pending deletion; replica, service-managed and
  deleted Secrets Manager secrets; EKS add-on pod identities and the access
  entries of managed node and Fargate roles; and WAFv2 web ACLs managed by
  Firewall Manager.
* **AWS messaging and APIs:** target-tracking alarms, AWS-managed event rules,
  default SNS topic policies, API Gateway v2 automatic deployments, and SNS
  HTTP subscriptions, EventBridge targets, API destinations and pipes, and API
  Gateway stages and integrations that appear to contain a credential.
* **GitHub:** organization owners and team-derived access are no longer
  imported as direct collaborators, nor child-team members as direct members.
  Webhooks with a secret are skipped, because GitHub returns only a mask, and
  so are webhooks whose URL may contain a credential. **Older output can
  contain `********` as the secret: do not apply changes to those webhooks**,
  or the mask becomes the real secret.
* **Google:** roles that Google grants to its own service agents, default App
  Engine and Compute Engine service accounts, self-managed and regional SSL
  certificates, SOA and apex NS records, failed or suspended Cloud SQL
  instances, Cloud SQL system databases and databases of stopped instances,
  the KMS `autokey` ring, and Pub/Sub subscriptions that are detached,
  orphaned, owned by Analytics Hub or push to a URL that may contain a
  credential.
* **Azure:** everything in a resource group that another Azure resource
  manages, private endpoint network interfaces, scale set NAT rules, apex NS
  and auto-registered DNS records, `$Default` consumer groups, and registry
  webhooks that may contain a credential. Use `-R` or an exact ID to import
  from a managed group; role assignments need `-R`. Security rules and routes
  are no longer repeated inside their network security group or route table.
* **Kubernetes:** Helm-owned objects, Helm release records, and objects that
  the control plane creates, such as default RBAC roles, system namespaces and
  `kube-root-ca.crt`. Select an exact ID to import any of these except release
  records.
* **Keycloak:** built-in clients, client scopes, roles and authentication
  flows, unless selected by exact ID, and empty default groups.
* **Datadog:** each dashboard or monitor has one resource type. Ended and
  canceled `downtime_schedule` entries are skipped unless selected by ID.

Cloud SQL, Cloud Run, AKS and PostgreSQL Flexible Server objects that are still
changing state stop the import instead of vanishing from it.

### Address and ID changes

* **AWS:** Lambda permissions now include the function and qualifier. EKS node
  groups include the cluster. RDS event subscriptions use their own name; they
  previously shared one ID. EKS child resources, Lambda aliases and IAM inline
  policies gain a digest when their names collide, and so do IAM policy
  attachments. API Gateway usage plans, API keys and VPC links that share a
  name gain their ID.
* **Google:** Cloud SQL database addresses now separate the instance and
  database with an escaped colon; their IDs are unchanged. Project IAM member
  IDs use `PROJECT/ROLE/PRINCIPAL`, and saved plans with the old form are
  rejected. KMS key ring IDs are full resource paths. Update saved filters.
* **Google KMS locations:** `kms` now reads the regions you select. Earlier
  releases always read only `global`. Use `--regions=global,us-central1` for
  both. `global` also covers multi-regions.
* **Azure:** resource ID casing now matches the provider. Labels gain a digest
  only when names collide.
* **GitHub:** branch protections now represent rules, not branches. The ID is
  the rule's node ID, the address uses its pattern, and branches protected
  only by a ruleset no longer appear. `repository:pattern` still works as a
  filter.
* **Keycloak:** service account role IDs are now `USER_ID/ROLE_ID`. Groups that
  share a name in one realm gain their ID in the address.
* **AWS filters:** a type filter for CloudWatch, EventBridge, Logs, WAFv2, KMS,
  EKS, API Gateway or DynamoDB now selects only the named types. For example,
  a rule filter no longer adds its targets. A REST API filter still includes
  that API's children. An S3 bucket or SNS topic ID filter also limits child
  resources to that parent, unless another filter names them.

### Import changes

* [AWS](docs/aws.md) adds Application Auto Scaling, PrivateLink endpoint
  services and explicitly selected Lambda image functions. ZIP functions still
  need their source restored by hand. Fixes include missing ACM certificates
  with other key types and detached internet gateways, and invalid output for
  alarms, event rules, schedules, DynamoDB tables and WAF rules.
* [PAN-OS](docs/panos.md) v2 now covers address, service and application
  groups, tags, zones, security profiles, interfaces, virtual routers, static
  routes, and ordered security and NAT rule subsets. Select rules with one
  import ID that lists their names in order and an adjacent pivot rule. Rules
  are imported only from a firewall vsys, never by the wildcard or as a whole
  rulebase.
* [Google](docs/gcp.md) adds Cloud Run, Cloud NAT, Secret Manager metadata and
  Artifact Registry. [Azure](docs/azure.md) adds AKS user node pools, managed
  identities selected by exact ID, PostgreSQL Flexible Server databases and
  firewall rules, load balancer and outbound rules, Log Analytics and role
  assignments. [GitHub](docs/github.md) adds rulesets, environments, Actions
  variables and labels. [Vault](docs/vault.md) adds identity entities and
  groups.
* Policy variables, templates and scripts that contain `${...}` or `%{...}` are
  now kept as literal text across AWS and PAN-OS v2. They previously produced
  invalid configuration, or could be evaluated by Terraform.
* API Gateway key values, Azure account keys and Keycloak client secrets are no
  longer written to generated state or HCL. A later Terraform refresh can still
  read them into state, and other output, such as Lambda environment variables,
  can contain secrets. Protect state and review output before sharing it.
* KMS keys whose external or CloudHSM key store is disconnected are imported
  with `is_enabled = false`. Check this before applying, because it would
  disable the key once the store reconnects.
* `terraformer recover` can clear an import that was killed before it began
  publishing. Pass every original output directory.
* When Terraformer itself knows why discovery failed, the error now says so.
  Provider error text is still withheld.
* `terraformer version --commit` prints the source commit, or `unknown` for
  builds without commit metadata.

### Verification and performance

* 415 resource types across 44 providers now have isolated discovery, refresh
  and no-change plan checks with both Terraform and OpenTofu, up from 141
  in 0.15.1. The checks use simulated APIs, not live accounts. They also deny
  discovery requests one at a time and reject unexpected API calls.
* Single-provider binaries are about 24% smaller at the median, and the AWS
  binary about 29%. The all-in-one binary is about the same size.
* Replaying 100,000 resources takes about 20% less time.
* Build all providers from source with
  `CGO_ENABLED=0 go build -tags=disable_grpc_modules,grpcnotrace`. On Apple
  silicon, omitting `CGO_ENABLED=0` can stop the Go linker with
  `machorelocsect: size mismatch`.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.15.1...v0.16.0>

## 0.15.1 — 2026-12-21

This patch fixes incomplete imports and invalid generated configuration.
Before replacing existing output, import into a fresh directory and compare
the inventory. In particular, check newly discovered IAM attachments against
existing state so each attachment has a single owner.

* **AWS:** Scope ECS, Lambda, CloudFront and IAM reads to selected resources.
  Unrelated denied reads no longer block targeted imports. Include
  customer-managed IAM group policy attachments and avoid managing role
  policies both inline and separately.
* **Yandex:** Follow continuation tokens for disks, instances, networks and
  subnets. Reject repeated cursors instead of looping or publishing a partial
  inventory.
* **IBM Cloud:** Preserve ordered IKE and IPsec policy settings without
  emitting conflicting deprecated scalar arguments.
* **Qualification:** Add isolated refresh and no-change plan coverage for
  nine AWS IAM families and eleven families across IBM Cloud, MikroTik,
  Tencent Cloud, Xen Orchestra and Yandex.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.15.0...v0.15.1>

## 0.15.0 — 2026-12-20

`0.15.0` adds opt-in PAN-OS v2 address imports and expands AWS discovery.
Before upgrading, back up state, plans, configuration and remote object
generations. Import into a fresh directory and bucket prefix, then compare
the inventory and review a Terraform or OpenTofu plan. Before applying,
reconcile old and new state so exactly one state owns each object.

### Breaking changes

* Remove `gmailfilter` and its standalone binaries. Use the Gmail API for
  mailbox labels and filters. Keep the original Terraformer binary for
  offline recovery of earlier plans; back up existing state before migrating.
* AWS Lex V1 (`lex`) and its Amazon Connect bot association are retired.
  Discover supported Lex V2 resources with `lexv2models`. Do not relabel V1
  state as V2. Regenerate affected plans in a fresh output directory.
* [Datadog](docs/datadog.md) now requires both API and application keys and
  access to the current user’s organization, even with validation disabled.
  Back up old output and rediscover in a fresh directory per site and
  organization. Old plans cannot establish the original organization.
* [Kubernetes](docs/kubernetes.md) and [Helm](docs/helm.md) require permission
  to get the `kube-system` namespace to verify the cluster UID. Regenerate
  unverified plans in fresh destinations; keep SQL stores separate.

### Import changes

* [PAN-OS](docs/panos.md) defaults to v1. Use `--panos-v2` only for fresh
  address imports with provider 2.0.15. Initialize a separate workspace;
  do not reuse v1 state or saved plans.
* [AWS](docs/aws.md) now discovers Lambda layer permissions, ECS daemons,
  CloudFront Anycast IP lists and connection groups. Check permissions and
  compare inventories before adopting new resources. Repeated cursors and
  later-page errors now stop discovery of RDS proxy children, cluster
  parameter groups, custom endpoints and EKS access entries and policies.
  Unsupported optional APIs can still be skipped on the first page.
* Lambda layer permissions require `lambda:GetLayerVersionPolicy`. Missing
  policies are skipped; other read errors fail discovery. Only a single
  `Allow` statement with a `Sid`, `lambda:GetLayerVersion`, the matching
  version ARN and an account-root or `*` principal is supported. The only
  supported condition is `StringEquals` on `aws:PrincipalOrgID` with `*`.
  Other policy shapes can be omitted even on successful imports.
* ECS skips daemons unless they are `ACTIVE` with exactly one current
  revision and identifiable capacity providers. Restore optional write-only
  deployment configuration manually. Compare ECS service and task set
  addresses if names contain underscores.
* [Keycloak](docs/keycloak.md) preserves role import identities and references
  across filtered imports. [commercetools](docs/commercetools.md) now pages
  through channels by ID instead of relying on a total count.

### Verification and performance

* The isolated provider suite now includes Kafka, Keycloak, Azure DevOps,
  commercetools and PAN-OS v2. Qualification applies to the tested resource
  families, not every resource in each provider.
* Non-Linux publication reuses the backup copy buffer without changing file
  synchronization or checksum verification.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.14.0...v0.15.0>

## 0.14.0 — 2026-12-19

`0.14.0` is a breaking upgrade from v0.13.20.
Back up your state, configuration, plans and remote object generations.
Use a fresh output directory and bucket prefix for the first import. Do not
edit a saved plan's version to force a migration.

### Highlights

* Import and replay now validate resource identities, provider sources and
  generated Terraform configuration before replacing output. Recovery can
  restore interrupted local and GCS batches.
* Smaller binaries keep GCS support. The all-in-one binary still includes
  all 44 supported provider commands. See [installation](README.md#installation)
  for individual providers, custom subsets and local-state-only builds.
* Faster resource matching, schema conversion and large HCL generation.
  Terraformer no longer replaces identical, verified local output on replay.

### Breaking changes and migration

* [AWS](docs/aws.md) discovery verifies the effective STS caller before import
  and publication. Use one destination per account, role and region. Renew
  expired credentials and rerun rather than switching identities mid-import.
  Custom AWS endpoint overrides are not supported for verified discovery.
* AzureRM, AzureAD, Azure DevOps, Google (including Beta), Auth0, commercetools,
  Okta, RabbitMQ and Vault now bind output to configured public targets.
  Regenerate plans that predate target binding. A configured endpoint is not
  proof of a caller's organization: keep separate destinations for different
  tenants and clusters even when their service URLs or profile names match.

* Remove the `metal` and `alicloud` commands, their SDKs and their standalone
  downloads. For archived Terraformer plans, keep the matching original
  executable for offline recovery (`terraformer-equinixmetal-*` for `metal`).
  Equinix Metal is discontinued. For Alibaba
  Cloud, use the [Alibaba Cloud Terraform provider](https://registry.terraform.io/providers/aliyun/alicloud/latest/docs)
  and its resource-specific import instructions.
* Drop AWS `appmesh`, `media_store`, `opsworks`, `pinpoint`, `qldb`, `waf`
  and `waf_regional` following [AWS service shutdowns](https://docs.aws.amazon.com/general/latest/gr/full_shutdown_services.html).
  Inventory replacement services separately. Use `wafv2_cloudfront` or
  `wafv2_regional`, not renamed Classic state. Regenerate plans without retired services.
* Use [OctopusDeploy/octopusdeploy](docs/octopus.md) and
  [vatesfr/xenorchestra](docs/xen.md) in freshly initialized workspaces.
  Regenerate plans rather than changing publisher strings in old state.
  Octopus no longer inventories accounts, feeds or certificates; project
  trigger addresses now include the ID.
* Follow the [Fastly](docs/fastly.md) resource and filter names even when
  selecting `service_v1`. For [Datadog](docs/datadog.md), replace legacy AWS
  integration selectors with `integration_aws_account` for role-based access.
  Application keys are no longer exported. RUM application IDs in filters,
  including the `application_id` part of retention filter IDs, must be UUIDs.
  Pin [PAN-OS](docs/panos.md) below v2: the v2 location model and import IDs
  are incompatible with v1 state.
* GCS bucket IAM imports now use individual members. Do not manage the same
  grant through both an authoritative policy or binding and a member. Back up
  state and reconcile ownership before applying. See [Google Cloud](docs/gcp.md).
* Azure `database` no longer discovers retired MariaDB, MySQL Single Server
  or PostgreSQL Single Server resources. Azure SQL remains. Flexible Server
  uses different resource IDs; do not rename Single Server state.
* Use [Logz.io](docs/logz.md) 1.19.0 or newer for `logzio_alert_v2` and
  [Honeycomb](docs/honeycombio.md) 0.44.0 or newer in the 0.x line for
  `honeycombio_flexible_board`. Regenerate `alerts` and `board` plans;
  classic boards cannot be converted by renaming state.
* [OpenStack](docs/openstack.md) now selects the volume type by Cinder API
  version. Use a separate configuration for legacy endpoints. For [Opal](docs/opal.md)
  pin 2.0.2 for all five types; 3.x does not recover required owner membership.
* [Helm](docs/helm.md) reads release metadata directly. Configure SQL storage
  explicitly; failed or corrupt reads stop the import instead of falling back
  to stale revisions. [Opsgenie](docs/opsgenie.md) remains available for
  migration. Set the correct regional endpoint before discovery.
* [Google and Google Beta](docs/gcp.md): remove `regionInstanceGroups` from
  selections and filters. A regional group is a data source. Use
  `regionInstanceGroupManagers` only to manage the manager itself.
* [Azure](docs/azure.md): regenerate Web Apps, packet captures and SQL resources
  against AzureRM 5.16.0. The OS, target type and SQL ownership determine the
  replacements; do not mechanically rename state. Containers use ARM IDs,
  blobs use escaped HTTPS IDs. Request `storage_blob` explicitly with Entra
  authentication. [Azure AD](docs/azuread.md) now uses Graph resource paths.
* [IBM Cloud](docs/ibmcloud.md): drop `ibm_certificate_manager`, `ibm_function`,
  `ibm_cloud_logdna` and `ibm_cloud_atracker`. Rediscover routes via
  `ibm_is_vpc_routing_table`, not `ibm_is_vpc_route`. Exclude actions, reports
  and VPN connections requiring pre-shared keys.
* [IONOS](docs/ionoscloud.md): remove Data Platform clusters and node pools,
  and MongoDB users. Keep `mongo_cluster` for supported v1 clusters.
* [Vault](docs/vault.md): AD, PKI and RabbitMQ backend selectors represent
  mounts, not credential configuration. Reconcile each mount only once.
  Regenerate AD roles and remove `generic_secret`, `cert_auth_backend_role`
  and `okta_auth_backend_user`.
* [GitLab](docs/gitlab.md) no longer exports CI variables or runner tokens.
  [Keycloak](docs/keycloak.md) drops the OpenID script mapper. Remove
  `okta_inline_hook`; older output could represent an event hook instead.
  Remove RabbitMQ `users` and `shovels`, and Tencent Cloud `elasticsearch`
  and `tcaplus`. MongoDB and MySQL imports no longer invent passwords.
  Manage omitted credentials separately, using your secret manager.
* [Grafana](docs/grafana.md) uses paginated search, UID-based addresses and
  inline dashboard JSON. Compare dashboards by UID, not title or slug.
* Keep credentials in the environment. Older plan files may contain plaintext
  tokens or passwords: rotate exposed credentials and securely retire obsolete
  copies. Keep new plans and state private too; resource data and filters can
  still contain secrets. See [plan configuration](README.md#planning) for replay settings.
* Go callers of the Okta adapter should use `Client()` with the v9 SDK instead
  of the v6 client or `ClientV6()`. This does not change CLI credentials.
* `--report` now requires a **new** filename per command. This protects both
  earlier reports and unrelated files accidentally selected as the destination.
  Reports are created with mode `0600`. Go callers of `cmd.Execute()` no longer
  call `FinalizeReport()` or `HasReportFailures()`; check the returned error for
  both import and report failures.

### Import safety

Use separate destinations for different accounts, regions and projects.
If you used an earlier development build, do not reuse or edit its ownership
manifest. GitHub, GitLab, Google (including beta), PAN-OS, Yandex, OpenStack,
Tencent Cloud, Keycloak, Opsgenie, Grafana, IBM Cloud, Kafka, New Relic and
Octopus Deploy now include explicit target information in
ownership checks. Even an unchanged target needs a new `--path-output` and,
for remote state, a fresh prefix. Compare the regenerated inventory against
your backup before switching over.
Terraformer will not assume ownership of files created by old versions. If
a service returns fewer resources than before, verify permissions, pagination
and filters. For intentional removals, import to a new destination, compare
the inventories and reconcile state deliberately.
Keep `.terraformer-manifest.json` with generated files. A missing manifest
does not authorize replacing existing remote state.

Imports stage output before publication. Use a filesystem that supports hard
links and file locking. Keep `.terraformer-publish.lock` in place. If a
`.terraformer-publish` journal remains, stop writers and back up every
affected directory, including hidden files, and remote state. From the
original working directory, pass **all** original module paths, for example:

```sh
terraformer recover generated/aws/vpc/ generated/aws/subnet/
```

For bucket state, include `--bucket gs://YOUR_BUCKET` and preserve the
original path spellings. Recovery cleans up committed journals without
reverting live output. If a file or object has changed, reconcile it with
your backup rather than deleting the journal to force a retry.

GCS uses the same normalized prefix as Terraform's backend. Check existing
objects before switching from absolute or noncanonical paths; older objects
are not moved automatically. An upload timeout can leave the outcome unknown.
If recovery cannot establish which generation belongs to the attempt, keep
the journal and backups, stop writers, and inspect object generation history
and audit logs. Reconcile local and remote state manually. An absent object
or a retry alone is not proof that an earlier upload cannot complete.

Direct imports retain verified provider-private data and resource identity in
state, not in HCL or editable plans. Replay refuses to replace prior state
containing these fields. Use direct import or a separate destination.
OpenTofu 1.11.14 omits Terraform identity fields in `state pull`
output; do not use that export to replace identity-bearing Terraform state.

Plan export uses a separate `plan.json.lock` directory. After an interruption,
confirm no exporter is running and back up the plan before removing that empty
lock directory. Run `terraform validate` and review `terraform plan` in the
regenerated workspace before applying anything.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.20...v0.14.0>

## 0.13.20 — 2026-12-12

`0.13.20` updates the Go toolchain and provider SDKs to address security
advisories. Building from source now requires Go 1.27.5 or later.

### Highlights

* Address six security advisories by updating Go to 1.27.5 and
  `golang.org/x/net` to v0.64.0.
* Update gRPC to v1.86.0 and refresh the Google Cloud, AWS and Azure SDKs.
* Align the Kubernetes API, client and CLI runtime modules at v0.37.4
  and update Helm to v4.3.3.
* Update the GitLab client to v3.64.0, Fastly to v19.5.0, Auth0 to v3.14.0
  and DigitalOcean to v1.254.0.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.19...v0.13.20>

## 0.13.19 — 2026-12-06

`0.13.19` updates provider SDKs while preserving existing resource discovery
and the Go 1.27.4 build baseline.

### Highlights

* Migrate GitHub and GitLab discovery to go-github v93 and GitLab client v3.
* Update Fastly to v19.4.1 and LaunchDarkly to v26.2.0, using the current
  Agent Control and stable authenticated Views APIs.
* Migrate Linode discovery to v3.0.1 and Okta discovery to v9.0.0 while
  preserving the exported Okta v6 client methods.
* Update TencentCloud CLB, common, and VPC SDK modules to v1.3.226 and the
  IBM networking SDK to v0.56.3.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.18...v0.13.19>

## 0.13.18 — 2026-12-06

`0.13.18` refreshes provider SDKs, fixes dependency security findings, and
raises the minimum Go toolchain for source builds to 1.27.4.

### Highlights

* Update the SAML and OpenTelemetry dependencies and remove the obsolete SAML
  vulnerability exception.
* Migrate Auth0 discovery to SDK v3 and seven Azure resource families to newer
  ARM SDKs. Cosmos DB discovery now follows continuation links; Network and
  Databricks retain their existing SDK types in exported methods.
* Use Cloud Build and Monitoring protobuf types from their Google Cloud SDKs.
  Update the Helm SDK to v4.3.2 and Kubernetes clients to v0.37.3.
* Refresh AWS, IBM, Logz.io, Okta, Yandex Cloud, and other provider clients.
  Update the HCL and cty libraries used for generated configuration and state.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.17...v0.13.18>

## 0.13.17 — 2026-11-09

`0.13.17` is a security, generated-output correctness, release packaging, and
dependency refresh patch.

### Highlights

* Stop writing PagerDuty tokens, Xen Orchestra credentials, and Grafana
  authentication and TLS keys into generated `provider.tf`. Generated
  configurations use the Terraform providers' credential environment variables.
  Gmail filter credential errors and HCL diagnostics no longer echo secret
  configuration values.
* Restrict `terraform.tfstate` and `plan.json` to owner-only access (`0600`),
  including existing files, and protect plan directories with `0700`.
* Emit `features {}` for AzureRM 2.x and later, and use `honeycombio` as the
  Honeycomb provider block name.
* Propagate IBM instance-group API errors instead of hanging, join child
  workers before returning, and fix policy references to instance-group
  managers.
* Update the Kubernetes client libraries to `v0.37` and move the supported
  Kubernetes window to 1.35–1.37.
* Build provider release binaries with cgo disabled and exclude test files
  from provider enumeration, removing 24 provider-less release artifacts.
* Move the Go baseline to `1.26.10` and update `klauspost/compress`,
  OpenTelemetry SDK, `oras-go`, and `go-jose` for security fixes. Keep the
  documented, unreachable no-fix SAML finding explicitly allowlisted.
* Pin `IBM/keyprotect-go-client` to `v0.17.3` after newer versions removed the
  root package required by the importer, and restore the module checksums.
* Refresh AWS, Azure, GCP, IBM, TencentCloud, Kubernetes, Helm, Keycloak, Okta,
  Mikrotik, Mackerel, and OctopusDeploy dependencies.
* Repair the report-only module vulnerability scan, restore Renovate tracking
  of pinned actions, run provider preflight for shared Go changes, and align
  full-suite CI with the bounded-parallel, pure-Go release build contract.
* Detect the OS and architecture in release installation instructions.
* Upgrade the static documentation site to patched Astro 7 and Starlight,
  resolving its critical/high dependency advisories while preserving Markdown
  rendering, search, and mobile navigation.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.16...v0.13.17>

## 0.13.16

`0.13.16` is an importer correctness, provider maintenance, toolchain, and
dependency refresh patch.

### Highlights

* Reject malformed import filters before provider initialization, preserve
  distinct Terraform resource types that share an import ID, and harden Datadog
  security notification-rule discovery against malformed API responses.
* Detect AWS security group dependency cycles across ingress and egress rules
  without dropping cross-account owner IDs or duplicating compound sources.
* Unify unsupported-resource taxonomy and its documentation checks across
  providers and the AWS gap inventory tooling.
* Move the Go baseline to `1.26.6`, restore Keycloak and Myrasec SDK
  compatibility, and include the `google.golang.org/grpc` security update.
* Refresh provider and client dependencies across AWS, Azure, GCP, IBM,
  TencentCloud, Yandex, Kubernetes, Cloudflare, DigitalOcean, monitoring, VCS,
  and shared Go module families.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.15...v0.13.16>

## 0.13.15

`0.13.15` is an AWS importer correctness, security/toolchain, provider SDK,
and CI reliability patch.

### Highlights

* Ignore external AWS security group references instead of emitting invalid
  Terraform dependencies for groups outside the imported set.
* Move the Go baseline to `1.26.5` to pick up standard-library vulnerability
  fixes, and skip no-op incremental lint analysis for dependency-only changes
  that otherwise exhaust runner memory.
* Refresh provider and client dependencies across AWS, Azure, GCP, IBM,
  TencentCloud, Yandex, Auth0, Okta, Opal, Linode, IONOS, Kubernetes, Helm,
  VCS, Fastly, and shared Go module families.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.14...v0.13.15>

## 0.13.14

`0.13.14` is a provider SDK migration, provider hardening, dependency refresh,
and release/CI reliability patch.

### Highlights

* Complete major provider SDK migration lanes for Cloudflare, Linode, and Okta,
  and harden discovery/import behavior across GitHub, Vultr, Auth0, Myrasec,
  and PAN-OS.
* Refresh provider and client dependencies across AWS, Azure, IBM,
  TencentCloud, DigitalOcean, Yandex, New Relic, monitoring, Fastly, GCP, and
  shared Go module families.
* Improve provider dependency CI and release reliability with additional
  test/vet/build/compatibility sharding, release asset staging hardening, and
  CI performance documentation.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.13...v0.13.14>

## 0.13.13

`0.13.13` is an AWS provider fix and dependency refresh patch.

### Highlights

* Harden AWS provider importer refresh edge cases.
* Refresh provider and client dependencies across AWS, Azure, GCP, IBM,
  TencentCloud, Yandex, Cloudflare, Auth0, DigitalOcean, GitLab, and HashiCorp
  Azure SDK families.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.12...v0.13.13>

## 0.13.12

`0.13.12` is a Kubernetes compatibility and provider dependency patch. It
rolls the Kubernetes support window forward to cover Kubernetes 1.34 through
1.36, refreshes several provider SDK families, and keeps the release checks
aligned with the current Go and vulnerability-scanning baseline.

### Highlights

* Add Kubernetes 1.36 API discovery coverage and shift the documented/tested
  Kubernetes provider support window from 1.33 through 1.35 to 1.34 through
  1.36.
* Keep generated Kubernetes/runtime resources skipped while updating native
  manifest coverage, unsupported-resource metadata, and Kubernetes docs for the
  new API window.
* Refresh provider dependencies across AWS, GCP, IBM, TencentCloud, Yandex, and
  Keycloak provider/client SDK families.
* Restore main-push CI coverage for tests, linting, and `govulncheck`.
* Bump the Go directive to `1.26.4` for standard-library vulnerability fixes
  required by the blocking source scan.
* Run the blocking source `govulncheck` scan at symbol level by default to
  reduce package-level false-positive noise.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.11...v0.13.12>

## 0.13.11

`0.13.11` is a provider dependency and release-safety patch. It rolls forward a
large provider/client SDK refresh and adds stronger preflight coverage so future
dependency updates compile, test, and pass release checks before publishing.

### Highlights

* Refresh provider and client SDK dependencies across AWS, GCP, Azure,
  Cloudflare, Auth0, HashiCorp, IBM, Kubernetes, monitoring, VCS, and community
  provider families.
* Add a provider dependency preflight path for dependency-sensitive PRs covering
  module tidiness, full builds, provider and command tests, vet, static diff
  checks, and Terraform compatibility scripts.
* Split vulnerability scanning into a blocking source `govulncheck` gate and a
  report-only module baseline.
* Add release preflight coverage for blocking source scanning, GoReleaser config
  validation, and snapshot release builds.
* Pin GitHub Actions dependencies to the latest immutable action revisions.
* Keep the blocking source vulnerability scan at package level by default so it
  remains release-blocking without the long symbol-level runtime.
* Update `golang.org/x/net` to `v0.55.0` to clear `GO-2026-5026`; `x/sys`
  moves to `v0.45.0` as part of that module update.
* Bump the Go directive to `1.26.3` for standard-library vulnerability fixes
  required by the blocking source scan.
* Let Renovate automerge future Go patch directive updates after checks while
  requiring manual approval for minor and major moves.
* Fan out provider binary generation by OS and architecture so release snapshot
  and publish jobs can reuse prebuilt provider assets without exhausting runner
  disk space.
* Fan out all-in-one binary generation and publish draft releases from prebuilt
  assets plus checksums to reduce peak release runner disk pressure.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.2...v0.13.11>

## 0.13.2

`0.13.2` is a focused AWS import correctness patch. It fixes refresh-stable
state seeding for selected AWS resources whose Terraform provider import/read
contracts differ from the raw AWS discovery identifiers.

### Highlights

* Preserve provider-readable state for Lambda runtime/recursion configuration
  and ECR account setting imports.
* Fix SSM maintenance window target/task filtering while keeping provider state
  IDs compatible with refresh.
* Keep GuardDuty organization-admin discovery and ACM validation-timeout
  handling narrowly scoped to provider/API semantics.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.1...v0.13.2>

## 0.13.1

`0.13.1` is a focused import-observability release. It makes partial import
failures visible through summaries, structured reports, categorized errors, and
auth-aware early exits so large provider runs fail fast and leave actionable
evidence.

### Highlights

* Add an import observability framework with end-of-run summaries, JSON
  `--report` output, and non-zero exits when imports or report writes fail.
* Classify import failures across auth, API, panic, rate-limit, empty,
  conversion, and unknown categories.
* Stop cascading provider-session failures after auth errors by skipping
  remaining services and recording skipped outcomes.
* Recover and report refresh worker panics so partial runs still produce usable
  import evidence.
* Update `golang.org/x/text` to `v0.37.0`.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.13.0...v0.13.1>

## 0.13.0

`0.13.0` is a major provider-coverage release. It adds Kafka and Helm
provider support, closes the Cloudflare and Datadog provider gap trackers, and
delivers a large AWS inventory expansion across networking, storage, AI/BI,
compute, and database service families. It also adds provider lifecycle docs and
unsupported-resource metadata workflows that keep broad imports bounded to
refreshable, user-owned configuration.

### Highlights

* Add Kafka provider support.
* Add Helm provider support.
* Complete the Cloudflare and Datadog provider gap close-out waves.
* Expand AWS provider inventory coverage across networking, storage, AI/BI,
  compute, database, security, governance, and long-tail service families.
* Close out Kubernetes provider coverage policy work for the Kubernetes 1.33
  through 1.35 support window.
* Add provider architecture, unsupported-resource metadata, labeler, and gap
  inventory practices for safer future provider expansion.

### New Providers

#### Kafka

* Add the `kafka` provider with `kafka_topic` and `kafka_acl` imports.
* Support broker configuration through CLI flags and environment variables,
  including TLS, SASL, OAuthBearer, and AWS IAM authentication paths.
* Keep generated configuration secret-free by relying on environment variables
  for passwords, private keys, access keys, session tokens, and OAuth material.
* Document quota and SCRAM credential limitations in unsupported metadata where
  the upstream provider import/read path cannot produce safe HCL.

#### Helm

* Add the `helm` provider and `helm_release` imports.
* Support broad latest-deployed release discovery across namespaces and exact
  filtered imports by provider-compatible `namespace/name` IDs.
* Reuse Helm and Kubernetes client configuration consistently between discovery
  and provider refresh.
* Avoid exporting authored values, rendered manifests, repository credentials,
  kubeconfig contents, Kubernetes credentials, and value-bearing release state.

### AWS Provider

This release delivers a major AWS inventory coverage wave while keeping the
broader AWS tracker open for future focused lanes.

* Expand networking coverage across Transit Gateway add-ons, Direct Connect,
  Network Manager, Route 53 Resolver, Global Accelerator, VPC IPAM, Verified
  Access, VPC Lattice, and related VPC adjunct resources.
* Expand S3 and S3Control storage coverage across bucket configuration, account
  public access blocks, access points, Access Grants, Multi-Region Access
  Points, Object Lambda access points, Storage Lens, and S3 Tables resources.
* Expand AI, BI, and customer engagement coverage across Bedrock, Bedrock Agent,
  Lex, Lex V2, QuickSight, SageMaker, Comprehend, Connect, Rekognition, and
  Transcribe resource families.
* Expand compute and database runtime coverage across EC2 capacity and traffic
  mirror resources, DocumentDB, DynamoDB exports and policy adjuncts,
  ElastiCache, MemoryDB, Neptune, RDS, Redshift, and Redshift Serverless.
* Continue post-`0.12.0` AWS correctness work for networking foundation
  resources, security/governance imports, conformance packs, composite alarms,
  event data stores, service-linked roles, server certificates, and KMS key
  policy imports.
* Harden AWS import safety with state/status filtering, regional-once and
  global discovery routing, duplicate ownership checks, provider refresh ID
  preservation, and evidence-backed unsupported metadata for resources that
  require secrets, acceptance workflows, unrecoverable authored fields, or
  action/runtime ownership.

### Cloudflare Provider

* Close the Cloudflare provider gap tracker (#335) with supported/deferred
  accounting across code, docs, and unsupported metadata.
* Expand imports across settings, storage children, R2/queues/Hyperdrive, Zero
  Trust Gateway, Zero Trust device/posture/DEX/DLP, security and API Shield,
  Email Security adjuncts, DNS and zone settings, network edge, media/platform,
  Workers, cert/TLS, connectivity directory services, and tunnel routes.
* Document Cloudflare-managed, request-style, runtime, secret-backed, and
  source-heavy resources as unsupported or deferred instead of emitting partial
  generated configuration.

### Datadog Provider

* Close the Datadog provider gap tracker (#336) with supported/deferred
  accounting across code, docs, and unsupported metadata.
* Expand imports across cloud cost and usage configuration, agentless scanning,
  CSM threats, AppSec WAF, modern integrations, org controls, IAM/access/key
  management, synthetics and downtime, dashboarding, incidents/workflows,
  webhooks, service catalog, product platform, observability pipelines, and logs
  destinations.
* Document unsafe secret-backed, runtime, or provider-limited resources in
  unsupported metadata so Datadog imports stay refreshable and reviewable.

### Kubernetes Provider

* Close the Kubernetes provider feature support tracker (#337).
* Add Kubernetes 1.33 through 1.35 API discovery matrix tests and docs.
* Clarify native API import policy, manifest-backed fallback behavior, and CRD
  handling for resources without first-class Terraform Kubernetes provider
  types.
* Document runtime, controller-generated, policy-skipped, and non-importable API
  resources in unsupported metadata.

### Provider Lifecycle And Maintainer Workflow

* Add a repo-level provider architecture guide covering provider lifecycle,
  service grouping, importability decisions, refresh-stable state, and
  close-out audits.
* Standardize provider-local `unsupported_resources.json` metadata and
  validation so unsafe resources are documented with concrete evidence.
* Add or refresh provider labeler rules for new providers and provider-family
  PRs.
* Improve close-out and gap inventory guidance so broad provider work reports
  supported, deferred, unsupported, and still-unclassified resources explicitly.

### Validation And Compatibility Notes

* Broad provider parity remains intentionally bounded by importability and
  safety. Terraformer still skips or defers resources whose provider read path,
  service API, or ownership model cannot reconstruct valid, refreshable HCL.
* Generated HCL avoids write-only credentials, private keys, tokens, rendered
  secret data, and other unrecoverable secret material.
* Importers increasingly filter transient, deleted, failed, provider-managed,
  runtime-generated, acceptance/handshake, and action-style resources before
  emitting Terraform state.
* Continue AWS provider gap work in #338. This release is a major AWS coverage
  wave, not a full upstream Terraform AWS provider parity claim.

**Full Changelog**: <https://github.com/chenrui333/terraformer/compare/v0.12.0...v0.13.0>

## 0.12.0

`0.12.0` is a broad AWS provider import-coverage release. It closes a large
set of safe Terraform AWS provider gaps, adds framework support needed by
endpoint-specific imports, and tightens discovery/filter behavior so generated
resources stay scoped and refreshable.

## What's Changed

### AWS Provider Import Coverage

* Expand AWS application, messaging, and integration coverage across API Gateway,
  EventBridge Scheduler and Pipes, Lambda child resources, ECS, App Runner, Batch,
  SESv2, chatbot, Chime, notifications, and customer engagement services such as
  Connect and Pinpoint.
* Expand AWS data and analytics coverage across DMS, DynamoDB global tables, Glue,
  Lake Formation, Athena, OpenSearch, Redshift Serverless, S3 Tables, and S3
  Control access points.
* Expand AWS security, identity, and governance coverage across SSO Admin,
  Identity Store, Access Analyzer, GuardDuty, Security Hub, Verified Access, IAM
  federation/account settings, and related governance resources.
* Expand AWS infrastructure and edge coverage across CloudWatch Logs, Route 53 and
  Resolver, Global Accelerator, EC2/VPC adjunct resources, EFS, storage/network
  management resources, and VPC Lattice.
* Add long-tail and media service coverage for AppStream, MWAA, IVS, IVS Chat,
  MediaStore, MediaPackage v2, MediaLive, Device Farm, Cloud9, DataPipeline, MQ,
  QLDB ledgers, and MediaConvert queues.
* Add AI, search, and end-user platform coverage for Bedrock, Bedrock Agent,
  SageMaker AI, Kendra, Comprehend, Transcribe, Rekognition, and related service
  families.

### Discovery, Filtering, And Import Safety

* Add AWS provider gap inventory tooling and unsupported-resource tracking so
  high-risk resources are documented instead of advertised as partial support.
* Improve typed filter handling for parent/child resources, including scoped
  discovery for relationship resources and high-cardinality definition resources.
* Add import-time provider configuration support for services that need endpoint
  bootstrap or service-specific provider reconfiguration during refresh.
* Harden discovery paths to skip provider-managed, system-managed, deleted,
  incomplete, or not independently importable resources while continuing to import
  customer-owned resources.
* Preserve provider refresh identity and important empty values for resources
  whose Terraform provider read paths require seeded state.

### Dependencies, CI, And Repository Maintenance

* Refresh AWS, GCP, Auth0, DigitalOcean, Azure, TencentCloud, Keycloak, Okta,
  Yandex Cloud, and related provider dependencies.
* Update GoReleaser workflow tooling and keep release automation on the
  `v`-prefixed tag path introduced in `v0.11.0`.
* Enable conservative Renovate automerge for dependency maintenance PRs.

### Follow-Up Tracking

* Continue AWS provider parity work in #338. The current wave intentionally keeps
  unsafe resources on the unsupported list when the Terraform provider lacks an
  importer, the service API cannot return required state, or resources are
  system-managed rather than customer-owned.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/v0.11.0...v0.12.0

## 0.11.0

`0.11.0` is a large provider-coverage and Terraform compatibility release. It
adds broad import support across AWS, Kubernetes, Datadog, Cloudflare, and
LaunchDarkly, moves generated state onto Terraform 1.x-compatible provider
source addresses, and hardens provider discovery so failures surface as returned
errors instead of silent skips or process exits.

## What's Changed

### Compatibility And Release Notes

* Add a Terraform 1.x state compatibility bridge, emit typed state attributes,
  and document support for Terraform CLI 1.9 through 1.14.
* Decouple Terraform compatibility code into `terraformutils/tfcompat` and add
  scheduled compatibility checks for Terraform state and provider registry
  behavior.
* Adopt `v`-prefixed release tags starting with `v0.11.0` so Go module version
  discovery works correctly. Earlier releases used plain tags such as `0.10.0`.
* Update MyraSec to the current provider client line and remove the obsolete
  `myrasec_ratelimit` resource from the documented support list.

### Provider Import Coverage

* Expand AWS coverage across API Gateway v2, AppConfig, App Mesh, AppSync,
  Backup, CloudFront, CloudWatch Logs/EventBridge, Cognito, Config, DynamoDB,
  ECR, ECS/Lambda, EKS, ElastiCache, Glue, IAM federation/account settings,
  Kinesis, MSK, RDS, S3 bucket configuration, Secrets Manager, SQS, and SSM.
* Expand Kubernetes coverage with modern typed resources, stable `v1` mappings,
  default service accounts, labels, node taints, ConfigMap and Secret data,
  workload environment variables, CRDs, and manifest-backed native API support
  for the Kubernetes 1.33 through 1.35 support window.
* Expand Datadog coverage with cloud inventory sync config, monitor JSON and
  notification/config policies, metric tag configuration, SLO corrections, spans
  and RUM metrics, RUM applications/retention filters, security monitoring
  filters and suppressions, sensitive data scanner resources, team resources,
  and On-Call resources.
* Expand Cloudflare coverage for Access/Zero Trust, certificates, DNS records,
  Email Routing, lists, load balancing, Logpush, Magic WAN, notifications,
  Pages, rulesets, storage resources, Turnstile, tunnels, waiting rooms, web
  analytics, and Workers resources.
* Expand LaunchDarkly coverage from project-only support to standalone
  environments, access tokens, AI/model resources, custom roles, destinations,
  feature-flag-related resources, metrics, relay proxy configuration, segments,
  teams, team members, views, view links, webhooks, and integrations.

### Discovery And Error Handling

* Return discovery/list/read errors from AWS, GCP, GitHub, GitLab, Okta, Logz.io,
  Keycloak, Azure, IBM, RabbitMQ, MyraSec, Datadog, Auth0, Opal, and shared
  provider paths instead of dropping failures during import discovery.
* Harden provider initialization by validating required and optional init args,
  clearing stale init/service state before retry and selection paths, staging
  optional state only after success, and surfacing ignored parse errors.
* Stop AWS pagination loops on empty continuation tokens and propagate nested
  AWS discovery errors for ECS, EFS children, and Organizations.
* Close Datadog and LaunchDarkly API response bodies and include stable IDs in
  LaunchDarkly generated resource names.
* Refactor shared provider setup and command generator registry code so provider
  metadata, service lookup, and selection behavior stay consistent.

### Dependencies, CI, And Repository Maintenance

* Refresh a large dependency set, including AWS SDK v2 service modules,
  Cloudflare, Datadog, LaunchDarkly, Auth0, GitLab, Azure helpers, Honeycomb,
  IBM SDKs, OctopusDeploy, MyraSec, CommerceTools, Alicloud TableStore, Okta,
  TencentCloud, Google APIs, and shared HashiCorp modules.
* Remove unused or incompatible dependency paths, including the old Terraform
  module dependency and several direct `+incompatible` module edges.
* Add command, terraformutils, provider name/ID extraction, low-coverage package,
  state compatibility, and provider registry compatibility tests.
* Clear the legacy lint baseline, suppress test-only gosec noise, add changed
  line lint behavior, cancel stale PR workflow runs, add provider PR labeling,
  and wire the release workflow to GoReleaser with draft releases.
* Replace legacy license boilerplate with SPDX headers and document the MPL-2.0
  boundary for Terraform compatibility code.

### Follow-Up Tracking

* Continue AWS provider parity work in #338. The current tracking snapshot has
  Terraformer importing about 407 AWS resource types against roughly 1,645
  Terraform AWS provider resources, with the remaining work split into
  practical service-family PRs.
* Continue Kubernetes close-out work in #337, including the Kubernetes 1.33
  through 1.35 native manifest policy, provider schema audit, intentionally
  unsupported resource documentation, and matrix fixtures for expected discovery
  behavior.
* Continue Datadog coverage work in #336. After the recent expansion, Terraformer
  has 61 registered Datadog services against about 130 upstream resources, with
  the remaining high-confidence importable gap tracked as follow-up waves.
* Continue Cloudflare coverage work in #335. The tracker separates useful
  importable resources from Cloudflare-managed, singleton, request-style, or
  write-only resources so parity work does not produce unusable generated HCL.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/0.10.0...v0.11.0

## 0.10.0

`0.10.0` is a minor maintenance release that continues Terraformer's post-fork
dependency recovery. It clears the known module-level vulnerability findings,
expands changed-line lint coverage, refreshes a large set of provider SDKs, and
keeps the remaining source-heavy provider and Terraform-core migrations tracked
separately for follow-up work.

## What's Changed

### Security And CI

* Update Okta SDK dependencies and replace the legacy `jwt-go` module path so
  `govulncheck` module scans are clean.
* Expand golangci-lint changed-line audit coverage.
* Let PR workflows run for branch-to-branch stacked PRs during large backlog
  triage.

### Dependency And Provider Maintenance

* Refresh Datadog, Okta, GitHub, Opsgenie, Fastly, Equinix Metal, PAN-OS, IBM,
  Azure, Keycloak, and shared HashiCorp/ZCL dependencies.
* Batch-update provider client libraries across Azure, IONOS, Mackerel,
  DigitalOcean, Linode, OpenStack, TencentCloud, Alicloud, Yandex, Grafana,
  PagerDuty, Mikrotik, Opal, NS1, and Logz.io.
* Migrate the Logz.io provider to the maintained Terraform client module.
* Migrate the Keycloak provider import path to the maintained module path.

### Follow-Up Tracking

* Track the remaining broad SDK and Terraform-core migrations in issue #155
  instead of blocking this release on source-heavy provider rewrites.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/0.9.0...0.10.0

## 0.9.0

`0.9.0` is a minor maintenance release that refreshes Terraformer's supported
toolchain and dependency base after the repo resumed active maintenance. It raises
the Go floor to 1.26.2, modernizes GitHub Actions and CI, restores dependency
automation with Renovate, and updates core provider dependencies across AWS, GCP,
Kubernetes, Azure, Heroku, Vault, and Terraform helper modules.

## What's Changed

### Toolchain And CI

* Raise the module directive to Go 1.26.2.
* Move GitHub Actions workflows onto Node.js 24-compatible actions.
* Split Go validation into tidy, build, test, and vet checks.
* Add non-blocking `govulncheck` module scanning.
* Pin lint tooling so required PR checks do not drift during dependency cleanup.

### Dependency And Provider Maintenance

* Replace Dependabot version-update setup with Renovate provider-scoped groups.
* Refresh security-sensitive Go modules, including Vault API, gRPC, Go JOSE,
  SAML/XML signature, logrus, go-getter, and xz.
* Update AWS SDK v2 service modules and migrate APIGatewayV2 off AWS SDK v1.
* Update GCP/OpenTelemetry and Kubernetes client libraries.
* Refresh smaller provider dependencies, including Heroku and Azure helpers.

### Repository Maintenance

* Add repository agent guidance for future maintenance work.
* Refresh repository maintenance status docs after the standalone fork migration.
* Add release-note categories, PR auto-labeling, and immutable-release guidance for
  future releases.

**Full Changelog**: https://github.com/chenrui333/terraformer/compare/0.8.30...0.9.0
