### Use with NS1

Example:

```
$ export NS1_APIKEY=[NS1_APIKEY]
$ terraformer import ns1 -r zone,monitoringjob,team
```

List of supported NS1 resources:

*   `monitoringjob`
    * `ns1_monitoringjob`
*   `team`
    * `ns1_team`
*   `zone`
    * `ns1_zone`
    * `ns1_record`
    * Filter zones by name or ID, for example `--filter=zone=example.com`, and records by ID.
