#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Downloads happen before isolation. Only the ephemeral CLI, provider mirror,
# generated test certificate and these fixtures are mounted into the container.
set -euo pipefail

cd "$(dirname "$0")/../.."
work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/functional.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
mkdir "$work/mirror"
export GOWORK=off CGO_ENABLED=0 PYTHONDONTWRITEBYTECODE=1
providers=(aws google google-beta azurerm azuread cloudflare datadog gitlab okta vault)
if (($#)); then providers=("$@"); fi
for name in "${providers[@]}"; do
  [[ $name =~ ^[a-z][a-z0-9-]*$ ]] || exit 2
done
cp "$(command -v terraform)" "$work/terraform"
cp "$(command -v tofu)" "$work/tofu"
go build -mod=readonly -tags=disable_grpc_modules -ldflags='-s -w' -o "$work/terraformer" .
for name in "${providers[@]}" kubernetes helm; do
  python3 - "$name" "$work/mirror" <<'PY'
import json
import shutil
import sys
from pathlib import Path
sys.path.insert(0, 'tests/providers')
from qualify import exported_schema, PINS
pin = json.loads(PINS.read_text())[sys.argv[1]]
exported_schema(shutil.which('terraform'), pin['source'], pin['version'], Path(sys.argv[2]))
PY
done
# OpenTofu's mirror walk requires a real registry directory, not a symlink.
cp -al "$work/mirror/registry.terraform.io" "$work/mirror/registry.opentofu.org"
go test -c -o "$work/kube.test" ./tests/kubernetes

python3 tests/providers/functional.py --hosts "${providers[@]}" > "$work/hosts"
hosts=()
san=DNS:localhost
while read -r name; do
  [[ $name =~ ^[[:alnum:].-]+$ ]] || exit 2
  san+=",DNS:$name"
  hosts+=(--add-host "$name:127.0.0.1")
done < "$work/hosts"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=localhost' -addext "subjectAltName=$san" \
  -keyout "$work/key.pem" -out "$work/cert.pem" 2>/dev/null

# No credentials, Docker socket, home directory or external network interface.
run=(docker run --rm --network=none --cap-drop=ALL --security-opt=no-new-privileges --read-only
  --user "$(id -u):$(id -g)" --tmpfs "/tmp:rw,exec,nosuid,size=512m"
  -v "$work:/tools:ro" -v "$PWD/tests/providers:/cases:ro" "${hosts[@]}"
  -e TFM_BINARY=/tools/terraformer -e TFM_PROVIDER_MIRROR=/tools/mirror
  -e TF_BINARY=/tools/terraform -e TOFU_BINARY=/tools/tofu
  python:3.13-slim-bookworm@sha256:f0fa218d5b06f9b9235024fa061cde2cb141f726de52134471053d2d9b5324a3)
status=0
"${run[@]}" /tools/kube.test -test.v -test.run '^TestKubernetesAndHelmImport$' || status=1
"${run[@]}" python3 -B /cases/functional.py "${providers[@]}" || status=1
exit "$status"
