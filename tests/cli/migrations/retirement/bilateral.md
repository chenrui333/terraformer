# Retire the legacy workload, not the shared network

Run from this directory with a local binary on `PATH`. All data is synthetic.
The offline CLI workflow runs each command below against `bilateral.json`.

Retention rules for this exercise: retain the VPC while the surviving endpoint references it. Freeze both state writers until the duplicate physical claim is reconciled. Keep the rollback cluster, subnet group and old subnet until the recovery window closes and a restore is verified. Never remove the previously observed security group on a denied read. These are operator rules, not deletion instructions.

Expect **3**. The VPC is shared and claimed across distinct lineages, not a replacement pair. The missing group blocks review even though the state records it.

```sh
terraformer migration-review --source source.json --destination destination.json --mapping \
  mapping.json --state legacy.json --bind 1:aws:111111111111:us-east-1 --destination-state \
  survivor.json --destination-bind 1:aws:111111111111:us-east-1 --show-identities \
  --detailed-exitcode
```

Expect **3**. Review the earlier capture separately to see the group’s old VPC dependency. Its presence then cannot fill today’s denied collection or establish present use.

```sh
terraformer migration-review --source previous.json --destination destination.json --mapping \
  mapping.json --state legacy.json --bind 1:aws:111111111111:us-east-1 --destination-state \
  survivor.json --destination-bind 1:aws:111111111111:us-east-1 --show-identities \
  --detailed-exitcode
```

Expect **6** and no report. The earlier survivor serial is rollback evidence, not another independent owner.

```sh
terraformer migration-review --source source.json --destination destination.json --mapping \
  mapping.json --state legacy.json --bind 1:aws:111111111111:us-east-1 --destination-state \
  survivor.json --destination-bind 1:aws:111111111111:us-east-1 --destination-state \
  backup.json --destination-bind 2:aws:111111111111:us-east-1 --show-identities \
  --detailed-exitcode
```
