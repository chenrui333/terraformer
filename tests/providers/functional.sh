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
# --upgrade compares the output of older releases with this source instead.
driver=functional.py
if [[ ${1:-} == --upgrade ]]; then driver=upgrade.py; shift; fi
# One signed installation per plugin, even if several isolated cases use it.
# Select either a whole publisher type or a single type_family fixture.
cases=()
declare -A plugins=()
cluster=false
selectors=("$@")
if ((${#selectors[@]} == 0)); then selectors=(all); fi
selection=$(python3 "tests/providers/$driver" --select "${selectors[@]}")
while read -r name; do
  if [[ $name == kubernetes ]]; then
    cluster=true
  else
    cases+=("$name")
    plugins[${name%%_*}]=1
  fi
done <<< "$selection"
if $cluster; then plugins[kubernetes]=1; plugins[helm]=1; fi
cp "$(command -v terraform)" "$work/terraform"
cp "$(command -v tofu)" "$work/tofu"
tags=disable_grpc_modules,grpcnotrace,validator_novalidatefn,tfm_select
for plugin in "${!plugins[@]}"; do
  case "$plugin" in
    azurerm) tags+=,tfm_azure ;;
    google-beta) tags+=,tfm_google ;;
    *) tags+=",tfm_$plugin" ;;
  esac
done
# Qualify the code that we ship, although no cache has objects with these flags.
# They do not change output, so --upgrade uses the cache.
flags=()
if [[ $driver == functional.py ]]; then read -ra flags < build/internal/selection/release-flags; fi
go build -mod=readonly -tags="$tags" "${flags[@]}" -ldflags='-s -w' -o "$work/terraformer" .
if [[ $driver == upgrade.py ]]; then
  versions=(v0.21.0)
  if [[ ${selectors[0]} != quick ]]; then versions+=(v0.22.0); fi
  for name in "${!plugins[@]}"; do
    for version in "${versions[@]}"; do
      file=$version/terraformer-$name-linux-amd64
      curl --fail --silent --show-error --location --retry 3 --create-dirs \
        "https://github.com/chenrui333/terraformer/releases/download/$file" -o "$work/$file"
      (cd "$work" && grep " $file\$" "$OLDPWD/tests/providers/upgrade.sha256" | sha256sum --check --quiet -)
      chmod +x "$work/$file"
    done
  done
fi
for name in "${!plugins[@]}"; do
  python3 - "$name" "$work" "${cases[@]}" <<'PY'
import json
import shutil
import sys
from pathlib import Path
sys.path.insert(0, 'tests/providers')
from qualify import exported_schema, version_for_case, PINS
pin = json.loads(PINS.read_text())[sys.argv[1]]
own = [case for case in sys.argv[3:] if case.split('_')[0] == sys.argv[1]]
# Terraformer rejects two versions in one mirror, so opt-in cases have their own.
for version in {version_for_case(pin, case) for case in own} or {pin['version']}:
    mirror = 'mirror' if version == pin['version'] else 'mirror-opt-in'
    exported_schema(shutil.which('terraform'), pin['source'], version, Path(sys.argv[2]) / mirror)
PY
done
# OpenTofu's mirror walk requires a real registry directory, not a symlink.
for mirror in "$work"/mirror*; do
  if [[ -d $mirror/registry.terraform.io ]]; then
    cp -al "$mirror/registry.terraform.io" "$mirror/registry.opentofu.org"
  fi
done
if $cluster; then go test -c -o "$work/kube.test" ./tests/kubernetes; fi
if [[ -v plugins[yandex] ]]; then
  go build -mod=readonly -o "$work/yandex-api" ./tests/providers/yandex
fi

touch "$work/hosts"
if ((${#cases[@]})); then
  python3 "tests/providers/$driver" --hosts "${cases[@]}" > "$work/hosts"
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
  -v "$work:/tools:ro" -v "$PWD/tests/providers:/src/tests/providers:ro" "${hosts[@]}"
  -e TFM_BINARY=/tools/terraformer -e TFM_PROVIDER_MIRROR=/tools/mirror
  -e TF_BINARY=/tools/terraform -e TOFU_BINARY=/tools/tofu
  python:3.13-slim-bookworm@sha256:f0fa218d5b06f9b9235024fa061cde2cb141f726de52134471053d2d9b5324a3)
# Each case gets its own container, and with it its own ports and hosts. The
# steps of a case wait for each other, so a runner has room for three cases.
if $cluster; then cases+=(kubernetes); fi
# shellcheck disable=SC2016 # expands in the container
python3 tests/providers/parallel.py 3 "${cases[@]}" -- "${run[@]}" sh -c '
  if [ "$1" = kubernetes ]; then
    exec /tools/kube.test -test.v -test.run "^TestKubernetesAndHelmImport$"
  fi
  exec python3 -B "/src/tests/providers/$0" "$1"' "$driver"
