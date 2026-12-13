### Use with RabbitMQ

Set `RABBITMQ_SERVER_URL` to the management API endpoint and supply
`RABBITMQ_USERNAME` and `RABBITMQ_PASSWORD` securely in the environment.

```sh
terraformer import rabbitmq --resources=vhosts,queues,exchanges
terraformer import rabbitmq --resources=vhosts --filter=vhost=jobs:orders
```

The `vhost` filter selects virtual hosts by name. It does not limit discovery
of queues or exchanges. Permissions retain the existing username as a literal.

Supported RabbitMQ services:

*   `bindings`
    * `rabbitmq_binding`
*   `exchanges`
    * `rabbitmq_exchange`
*   `permissions`
    * `rabbitmq_permissions`
*   `policies`
    * `rabbitmq_policy`
*   `queues`
    * `rabbitmq_queue`
*   `vhosts`
    * `rabbitmq_vhost`

#### Removed selectors

* `users`: `cyrilgdn/rabbitmq` 1.10.1 requires `rabbitmq_user.password`.
  Refresh returns the name and tags, not the password. A password hash
  cannot substitute for this field.
* `shovels`: `rabbitmq_shovel` requires source and destination URIs. The
  provider copies only the first URI on each side into state, potentially
  exposing embedded credentials or losing failover endpoints. Discovery by
  name and virtual host cannot distinguish these cases.

Do not replay old import plans. Back up existing state securely and keep user
and shovel configuration under separate management. Review any existing
shovel exports for exposed credentials and rotate affected credentials.
Regenerate the remaining services in a clean directory and stop if the plan
would delete users or shovels. See [the evidence](../providers/rabbitmq/unsupported_resources.json).
