### Use with [Mikrotik](https://wiki.mikrotik.com/wiki/Manual:TOC)

This provider uses the [terraform-provider-mikrotik](https://github.com/ddelnano/terraform-provider-mikrotik). The terraformer provider was built by [Dom Del Nano](https://github.com/ddelnano).

Import was tested with provider 0.16.1 and RouterOS 7.25.3 and 7.24.8. The
provider does not manage the `server` or `lease-time` of a lease, so the
generated configuration leaves them out.

Set `MIKROTIK_HOST` to the router's hostname and API port (for example,
`router.example.com:8728`). Supply `MIKROTIK_USER` and `MIKROTIK_PASSWORD`
securely in the environment.

```sh
terraformer import mikrotik --resources=dhcp_lease

# Import only static IPs
terraformer import mikrotik --resources=dhcp_lease --filter='Name=dynamic;Value=false'
```

List of supported mikrotik resources:

* `dhcp_lease`
    * `mikrotik_dhcp_lease`