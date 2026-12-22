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
# One signed installation per plugin, even if several isolated cases use it.
# Select either a whole publisher type or a single type_family fixture.
cases=()
declare -A plugins=()
cluster=false
selectors=("$@")
if ((${#selectors[@]} == 0)); then selectors=(all); fi
for selector in "${selectors[@]}"; do
  [[ $selector =~ ^[a-z][a-z0-9_-]*$ ]] || exit 2
  case "$selector" in
    all|kubernetes|helm) cluster=true ;;
  esac
  matched=false
  for file in tests/providers/*_case.py; do
    name=${file##*/}
    name=${name%_case.py}
    plugin=${name%%_*}
    if [[ $selector == all || $selector == "$plugin" || $selector == "$name" ]]; then
      matched=true
      cases+=("$name")
      plugins[$plugin]=1
    fi
  done
  if [[ $selector == all || $selector == google-beta ]]; then
    cases+=(google-beta)
    plugins[google-beta]=1
  elif [[ $selector != kubernetes && $selector != helm && $matched == false ]]; then
    echo "No functional fixture for $selector" >&2
    exit 2
  fi
done
if $cluster; then plugins[kubernetes]=1; plugins[helm]=1; fi
cp "$(command -v terraform)" "$work/terraform"
cp "$(command -v tofu)" "$work/tofu"
tags=disable_grpc_modules,tfm_select
for plugin in "${!plugins[@]}"; do
  case "$plugin" in
    azurerm) tags+=,tfm_azure ;;
    google-beta) tags+=,tfm_google ;;
    *) tags+=",tfm_$plugin" ;;
  esac
done
go build -mod=readonly -tags="$tags" -ldflags='-s -w' -o "$work/terraformer" .
for name in "${!plugins[@]}"; do
  python3 - "$name" "$work/mirror" "${cases[@]}" <<'PY'
import json
import shutil
import sys
from pathlib import Path
sys.path.insert(0, 'tests/providers')
from qualify import exported_schema, PINS
pin = json.loads(PINS.read_text())[sys.argv[1]]
version = pin['version']
opt_in = pin.get('opt_in', {}).get('fixture')
# Sibling cases such as <fixture>_empty use the same opt-in version.
if opt_in and any((case + '_').startswith(opt_in + '_') for case in sys.argv[3:]):
    version = pin['opt_in']['version']
exported_schema(shutil.which('terraform'), pin['source'], version, Path(sys.argv[2]))
PY
done
# OpenTofu's mirror walk requires a real registry directory, not a symlink.
cp -al "$work/mirror/registry.terraform.io" "$work/mirror/registry.opentofu.org"
if $cluster; then go test -c -o "$work/kube.test" ./tests/kubernetes; fi
if [[ -v plugins[yandex] ]]; then
  go build -mod=readonly -o "$work/yandex-api" ./tests/providers/yandex
fi

touch "$work/hosts"
if ((${#cases[@]})); then
  python3 tests/providers/functional.py --hosts "${cases[@]}" > "$work/hosts"
fi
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
if $cluster; then
  "${run[@]}" /tools/kube.test -test.v -test.run '^TestKubernetesAndHelmImport$' || status=1
fi
if ((${#cases[@]})); then
  "${run[@]}" python3 -B /cases/functional.py "${cases[@]}" || status=1
fi
exit "$status"
