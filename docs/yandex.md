### Use with Yandex Cloud

Use one authentication method for discovery and Terraform refresh.
Terraformer no longer exchanges [Yandex OAuth tokens](https://yandex.cloud/en/docs/iam/concepts/authorization/oauth-token).
Replace an old `YC_TOKEN` with an [IAM token](https://yandex.cloud/en/docs/iam/concepts/authorization/iam-token)
from an authenticated `yc` CLI profile:

```sh
unset YC_SERVICE_ACCOUNT_KEY_FILE
YC_TOKEN="$(yc iam create-token)" || exit 1
export YC_TOKEN
./terraformer import yandex -r subnet --folder_ids folder-id-1,folder-id-2
```

IAM tokens last at most 12 hours. Renew the token before it expires.
For automation, unset `YC_TOKEN` and choose either of these
[service account options](https://registry.terraform.io/providers/yandex-cloud/yandex/latest/docs):

* Set `YC_SERVICE_ACCOUNT_KEY_FILE` to an authorized service account key file path or its JSON contents.
* On a Yandex Compute VM, attach a service account and leave both variables unset.

Keep credentials out of generated configuration and version control.

List of supported Yandex resources:

*   `disk`
    * `yandex_compute_disk`
*   `instance`
    * `yandex_compute_instance`
*   `network`
    * `yandex_vpc_network`
*   `subnet`
    * `yandex_vpc_subnet`

Your `tf` and `tfstate` files are written by default to
`generated/yandex/<folder-id>/<service>`.