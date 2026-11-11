# Copyright 2026, Asterisk4Magisk contributors
# SPDX-License-Identifier: GPL-3.0

"""Build an abox-plugin executable for Android.

  python scripts/build.py vendor --plugin NAME   # vendor + patch dependencies
  python scripts/build.py test --plugin NAME     # vendor, then go vet/test on the host
  python scripts/build.py build --plugin NAME --out DIR [--abi ABI ...] [--version V]

NAME is a Go module directory at the repository root (sudoku, vless).
`build` writes DIR/<abi>/lib<NAME>.so for every ABI (all four by default).
Dependencies are vendored into NAME/vendor and patched there; the Go module
cache is never modified.
"""
import argparse
import os
import platform
import re
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PLUGINS = ('sudoku', 'vless')
# Xray's Android build pulls in github.com/wlynxg/anet, which links to net
# internals; Xray's own release build passes the same flag.
EXTRA_LDFLAGS = {'sudoku': '', 'vless': ' -checklinkname=0'}
MIN_API = 26

ABIS = {
    'arm64-v8a': ('arm64', None, 'aarch64-linux-android'),
    'armeabi-v7a': ('arm', '7', 'armv7a-linux-androideabi'),
    'x86': ('386', None, 'i686-linux-android'),
    'x86_64': ('amd64', None, 'x86_64-linux-android'),
}

# Surgical text patches on vendored sources per plugin, as (path relative to
# the plugin's vendor directory, old, new). Each old snippet must occur
# exactly once; a dependency bump that moves it fails the build and a human
# re-verifies the anchor.
PATCHES = {'sudoku': (
    # The HTTPMask WebSocket transport dials with its own net.Dialer and
    # ignores TunnelDialOptions.DialContext, which every other transport
    # honours. The plugin needs it for the protect socket and the core's
    # loopback mapping port, or WebSocket nodes loop into the VPN.
    (
        'github.com/sagernet/sing-box/transport/sudoku/obfs/httpmask/client_ws.go',
        '\t\tDialContext: func(dialCtx context.Context, network, addr string) (net.Conn, error) {\n'
        '\t\t\td := dnsutil.OutboundDialer(0)\n'
        '\t\t\tif addr == urlHost {\n'
        '\t\t\t\taddr = dialAddr\n'
        '\t\t\t}\n'
        '\t\t\treturn d.DialContext(dialCtx, network, addr)\n'
        '\t\t},\n',
        '\t\tDialContext: func(dialCtx context.Context, network, addr string) (net.Conn, error) {\n'
        '\t\t\tif addr == urlHost {\n'
        '\t\t\t\taddr = dialAddr\n'
        '\t\t\t}\n'
        '\t\t\tif opts.DialContext != nil {\n'
        '\t\t\t\treturn opts.DialContext(dialCtx, network, addr)\n'
        '\t\t\t}\n'
        '\t\t\treturn dnsutil.OutboundDialer(0).DialContext(dialCtx, network, addr)\n'
        '\t\t},\n',
    ),
), 'vless': ()}


def module_dir(plugin):
    return ROOT / plugin


def run(command, cwd, env=None):
    print('+', ' '.join(str(part) for part in command), flush=True)
    subprocess.run([str(part) for part in command], cwd=cwd, env=env, check=True)


def replace_once(text, old, new, path):
    count = text.count(old)
    if count != 1:
        raise SystemExit(f'{path}: expected exactly one patch anchor, found {count}')
    return text.replace(old, new, 1)


def vendor(plugin):
    module = module_dir(plugin)
    run(['go', 'mod', 'vendor'], cwd=module)
    for relative, old, new in PATCHES[plugin]:
        path = module / 'vendor' / relative
        if not path.is_file():
            raise SystemExit(f'missing vendored file for patch: {path}')
        text = path.read_text(encoding='utf-8')
        path.write_text(replace_once(text, old, new, path), encoding='utf-8', newline='\n')
        print(f'patched {path.relative_to(module)}')


def go_env(extra):
    env = dict(os.environ)
    env['GOFLAGS'] = '-mod=vendor'
    env.update(extra)
    return env


def test(plugin):
    vendor(plugin)
    env = go_env({})
    run(['go', 'vet', './...'], cwd=module_dir(plugin), env=env)
    run(['go', 'test', '-count=1', './...'], cwd=module_dir(plugin), env=env)


def local_property(key):
    """A path from android/local.properties, with Java properties escapes undone."""
    properties = ROOT / 'android' / 'local.properties'
    if not properties.is_file():
        return None
    for line in properties.read_text(encoding='utf-8').splitlines():
        if line.startswith(key + '='):
            value = line.split('=', 1)[1].strip().replace('\\:', ':').replace('\\\\', '\\')
            if value and Path(value).is_dir():
                return Path(value)
    return None


def sdk_dir():
    for name in ('ANDROID_HOME', 'ANDROID_SDK_ROOT'):
        value = os.environ.get(name)
        if value and Path(value).is_dir():
            return Path(value)
    return local_property('sdk.dir')


def version_key(path):
    return [int(part) if part.isdigit() else part for part in re.split(r'(\d+)', path.name)]


def ndk_dir():
    for name in ('ANDROID_NDK_HOME', 'ANDROID_NDK_ROOT'):
        value = os.environ.get(name)
        if value and Path(value).is_dir():
            return Path(value)
    configured = local_property('ndk.dir')
    if configured:
        return configured
    sdk = sdk_dir()
    if sdk and (sdk / 'ndk').is_dir():
        candidates = sorted((path for path in (sdk / 'ndk').iterdir() if path.is_dir()), key=version_key)
        if candidates:
            return candidates[-1]
    raise SystemExit('Android NDK not found: set ANDROID_NDK_HOME or ANDROID_HOME')


def ndk_clang(ndk):
    system = platform.system()
    host = {'Windows': 'windows-x86_64', 'Linux': 'linux-x86_64', 'Darwin': 'darwin-x86_64'}.get(system)
    if host is None:
        raise SystemExit(f'unsupported build host: {system}')
    clang = ndk / 'toolchains' / 'llvm' / 'prebuilt' / host / 'bin' / ('clang.exe' if system == 'Windows' else 'clang')
    if not clang.is_file():
        raise SystemExit(f'NDK clang not found: {clang}')
    return clang


def quoted(path):
    text = str(path)
    return f'"{text}"' if ' ' in text else text


def build(plugin, out, abis, version):
    vendor(plugin)
    clang = ndk_clang(ndk_dir())
    out.mkdir(parents=True, exist_ok=True)
    for abi in abis:
        goarch, goarm, triple = ABIS[abi]
        target = out / abi / f'lib{plugin}.so'
        target.parent.mkdir(parents=True, exist_ok=True)
        extra = {
            'CGO_ENABLED': '1',
            'GOOS': 'android',
            'GOARCH': goarch,
            # cgo resolves server names with bionic's getaddrinfo, like husi's plugins.
            'CC': f'{quoted(clang)} --target={triple}{MIN_API}',
        }
        if goarm:
            extra['GOARM'] = goarm
        run(
            [
                'go', 'build', '-trimpath', '-buildvcs=false',
                '-ldflags', f'-s -w -buildid= -X main.version={version}{EXTRA_LDFLAGS[plugin]}',
                '-o', target, '.',
            ],
            cwd=module_dir(plugin),
            env=go_env(extra),
        )


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest='command', required=True)
    for name in ('vendor', 'test'):
        commands.add_parser(name).add_argument('--plugin', choices=PLUGINS, required=True)
    build_parser = commands.add_parser('build')
    build_parser.add_argument('--plugin', choices=PLUGINS, required=True)
    build_parser.add_argument('--out', type=Path, required=True)
    build_parser.add_argument('--abi', action='append', choices=sorted(ABIS), dest='abis')
    build_parser.add_argument('--version', default='dev')
    args = parser.parse_args()
    if shutil.which('go') is None:
        raise SystemExit('go not found in PATH')
    if args.command == 'vendor':
        vendor(args.plugin)
    elif args.command == 'test':
        test(args.plugin)
    else:
        build(args.plugin, args.out.resolve(), args.abis or list(ABIS), args.version)


if __name__ == '__main__':
    sys.exit(main())
