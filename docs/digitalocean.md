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

#### Names shared across clusters

Databases, replicas, users and connection pools that share a name across
clusters get the cluster ID in their address. Other objects that share a name
get their own ID as a suffix. This applies only if several of them remain after
filtering: an object that a filter selects alone keeps its plain address.
Filters for databases, replicas and users accept the name, or
`CLUSTER_ID/database/NAME`, `CLUSTER_ID/replicas/NAME` or
`CLUSTER_ID/user/NAME`.
