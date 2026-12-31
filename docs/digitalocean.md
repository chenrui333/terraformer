### Use with DigitalOcean

Example:

```
export DIGITALOCEAN_TOKEN=[DIGITALOCEAN_TOKEN]
./terraformer import digitalocean -r project,droplet
```

List of supported DigitalOcean resources:

*   `cdn`
    * `digitalocean_cdn`
*   `certificate`
    * `digitalocean_certificate`
*   `database_cluster`
    * `digitalocean_database_cluster`
    * `digitalocean_database_connection_pool`
    * `digitalocean_database_db`
    * `digitalocean_database_replica`
    * `digitalocean_database_user`
*   `domain`
    * `digitalocean_domain`
    * `digitalocean_record`
*   `droplet`
    * `digitalocean_droplet`
*   `droplet_snapshot`
    * `digitalocean_droplet_snapshot`
*   `firewall`
    * `digitalocean_firewall`
*   `floating_ip`
    * `digitalocean_floating_ip`
*   `kubernetes_cluster`
    * `digitalocean_kubernetes_cluster`
    * `digitalocean_kubernetes_node_pool`
*   `loadbalancer`
    * `digitalocean_loadbalancer`
*   `project`
    * `digitalocean_project`
*   `ssh_key`
    * `digitalocean_ssh_key`
*   `tag`
    * `digitalocean_tag`
*   `volume`
    * `digitalocean_volume`
*   `volume_snapshot`
    * `digitalocean_volume_snapshot`
*   `vpc`
    * `digitalocean_vpc`

#### Passwords and kubeconfigs

Terraformer leaves database passwords, connection URIs with a password and the
kubeconfig of a cluster out of its output. Nothing changes in DigitalOcean. The
next Terraform refresh reads them into state again, so protect your state.

#### Certificates

The ID of a `digitalocean_certificate` is its name, because the UUID changes when
a Let's Encrypt certificate is renewed. Filter by the name:

```
./terraformer import digitalocean -r certificate --filter=certificate=NAME
```

This needs provider 2.0.0 or later. The provider takes the first certificate that
has the name, so certificates that share a name are skipped, or rejected if
selected by that name. DigitalOcean cannot rename a certificate. To import one,
first replace it with a certificate that has its own name, move its load balancers
and CDN endpoints, and delete the old one.

The provider does not read the content of a custom certificate. **Do not add
`private_key`, `leaf_certificate` or `certificate_chain` to an imported one**:
Terraform would replace the live certificate.

#### Names shared across clusters

Databases, replicas, users and connection pools that share a name across
clusters get the cluster ID in their address. Other objects that share a name
get their own ID as a suffix. This applies only if several of them remain after
filtering: an object that a filter selects alone keeps its plain address.
Filters for databases, replicas and users accept the name, or
`CLUSTER_ID/database/NAME`, `CLUSTER_ID/replicas/NAME` or
`CLUSTER_ID/user/NAME`.
