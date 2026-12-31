# SPDX-License-Identifier: Apache-2.0
"""Download plugins and public registry data before an isolated run.

This is the only step with a network. It starts nothing that it downloads, sends
no credentials and uses no settings of the user or of the environment.

fetch.py versions FILE   write the published versions of every pinned provider
"""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import http.client
import io
import json
from pathlib import Path
import platform
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
import zipfile

REGISTRY = 'https://registry.terraform.io/v1/providers'
PINS = Path(__file__).resolve().parents[1] / 'providers/pins.json'


def read(url):
    if not url.startswith('https://'):
        raise ValueError(f'not https: {url}')
    # Without this handler, Python takes proxies from the environment.
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    for attempt in range(1, 4):
        try:
            with opener.open(urllib.request.Request(url, headers={'User-Agent': 'terraformer-tests'}), timeout=120) as response:
                return response.read()
        except (urllib.error.URLError, http.client.HTTPException, TimeoutError, ConnectionError) as error:
            if attempt == 3 or isinstance(error, urllib.error.HTTPError) and error.code != 429 and error.code < 500:
                raise
            time.sleep(attempt * 2)


def signed(data, signature, keys):
    """Tell if one of the keys that the registry lists for a publisher made this signature."""
    with tempfile.TemporaryDirectory() as home:
        gpg = ['gpg', '--batch', '--no-options', '--homedir', home, '--status-fd', '1']
        for name, content in (('data', data), ('signature', signature), ('keys', '\n'.join(keys).encode())):
            Path(home, name).write_bytes(content)
        env = {'PATH': '/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin', 'HOME': home}
        options = {'env': env, 'stdin': subprocess.DEVNULL, 'stderr': subprocess.PIPE, 'stdout': subprocess.PIPE, 'text': True, 'timeout': 60}
        subprocess.run([*gpg, '--import', f'{home}/keys'], **options)
        status = subprocess.run([*gpg, '--verify', f'{home}/signature', f'{home}/data'], **options).stdout
        # A key can expire after it signed a release. Terraform accepts that too.
        return '[GNUPG:] VALIDSIG ' in status and '[GNUPG:] REVKEYSIG ' not in status


def architecture():
    return {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine(), platform.machine())


def provider(source, version, mirror):
    """Unpack a signed Linux plugin into a filesystem mirror. Return the folder of its version."""
    system = f'linux_{architecture()}'
    package = json.loads(read(f'{REGISTRY}/{source}/{version}/download/{system.replace("_", "/")}'))
    sums = read(package['shasums_url'])
    if not signed(sums, read(package['shasums_signature_url']), [key['ascii_armor'] for key in package['signing_keys']['gpg_public_keys']]):
        raise ValueError(f'{source} {version}: no valid signature')
    archive = read(package['download_url'])
    digest = hashlib.sha256(archive).hexdigest()
    if [digest, package['filename']] not in [line.split() for line in sums.decode().splitlines()] or digest != package['shasum']:
        raise ValueError(f'{source} {version}: wrong checksum')
    folder = Path(mirror, 'registry.terraform.io', source.lower(), version)
    with zipfile.ZipFile(io.BytesIO(archive)) as files:
        files.extractall(folder / system)
    for file in (folder / system).glob('terraform-provider-*'):
        file.chmod(0o755)
    return folder


def versions(source):
    return json.loads(read(f'{REGISTRY}/{source}/versions'))['versions']


def main():
    command, target = sys.argv[1:]
    if command != 'versions':
        raise SystemExit(__doc__)
    sources = sorted({pin['source'].lower() for pin in json.loads(PINS.read_text()).values()})
    with ThreadPoolExecutor(8) as pool:
        Path(target).write_text(json.dumps(dict(zip(sources, pool.map(versions, sources)))))


if __name__ == '__main__':
    main()
