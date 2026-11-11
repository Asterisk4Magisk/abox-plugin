# Copyright 2026, Asterisk4Magisk contributors
# SPDX-License-Identifier: GPL-3.0

"""Check stable plugin upstream releases and decide whether to publish a release.

Each plugin's versionName in android/gradle.properties is its upstream tag,
optionally suffixed -android.N, and its versionCode
grows with every change. One release carries every plugin and is tagged with
its UTC build time (yyyyMMddHHmm); a release is due when a plugin's version
differs from the latest published release.
"""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import urllib.error
import urllib.parse
import urllib.request

PROPERTIES = 'android/gradle.properties'
NUMBER = r'(?:0|[1-9]\d*)'
ABIS = ('arm64-v8a', 'armeabi-v7a', 'x86', 'x86_64', 'universal')
PLUGINS = {
    'sudoku': dict(
        upstream='SUDOKU-ASCII/sudoku-sing-box',
        module='github.com/sagernet/sing-box',
        fork='github.com/SUDOKU-ASCII/sudoku-sing-box',
        pattern=rf'v({NUMBER})\.({NUMBER})\.({NUMBER})-sudoku((?:\.{NUMBER})+)(?:-r([1-9]\d*))?',
    ),
    'vless': dict(
        upstream='XTLS/Xray-core',
        module='github.com/xtls/xray-core',
        pattern=rf'v({NUMBER})\.({NUMBER})\.({NUMBER})',
    ),
}


def upstream_tag(plugin, version_name):
    """The upstream tag a versionName such as v26.11.9-android.2 builds."""
    match = re.fullmatch(rf'({PLUGINS[plugin]["pattern"]})(?:-android\.[1-9]\d*)?', version_name)
    if not match:
        raise ValueError(f'Not a {plugin} versionName: {version_name!r}')
    return match.group(1)


def version(plugin, tag):
    """Sortable version of an upstream tag (no -android.N suffix)."""
    match = re.fullmatch(PLUGINS[plugin]['pattern'], tag)
    if not match:
        raise ValueError(f'Not a {plugin} upstream tag: {tag!r}')
    groups = match.groups()
    numbers = tuple(map(int, groups[:3]))
    if plugin == 'sudoku':
        return (*numbers, tuple(map(int, groups[3][1:].split('.'))), int(groups[4] or 0))
    return numbers


def select_stable(plugin, releases):
    tags = [r['tag_name'] for r in releases
            if not r.get('draft') and not r.get('prerelease')
            and re.fullmatch(PLUGINS[plugin]['pattern'], r.get('tag_name', ''))]
    if not tags:
        raise ValueError(f'{PLUGINS[plugin]["upstream"]} has no published stable release')
    return max(tags, key=lambda tag: version(plugin, tag))


def plan_update(plugin, version_name, version_code, latest):
    """Move a plugin to a newer upstream tag; a plugin never moves backwards."""
    update = version(plugin, latest) > version(plugin, upstream_tag(plugin, version_name))
    return dict(plugin=plugin, update=update, tag=latest if update else upstream_tag(plugin, version_name),
                version_name=latest if update else version_name,
                version_code=version_code + 1 if update else version_code)


def asset_name(plugin, version_name, version_code, abi):
    return f'{plugin}-plugin_{version_name}-{version_code}-{abi}.apk'


def released_versions(assets):
    """{plugin: (versionName, versionCode)} from a release's APK asset names."""
    result = {}
    for name in assets:
        for plugin in PLUGINS:
            match = re.fullmatch(rf'{plugin}-plugin_(.+)-(\d+)-({"|".join(ABIS)})\.apk', name)
            if match:
                found = (match.group(1), int(match.group(2)))
                if result.setdefault(plugin, found) != found:
                    raise ValueError(f'Release carries two {plugin} versions: {result[plugin]} and {found}')
    return result


def compare(plans, released):
    """Mark each planned plugin new, updated or unchanged against the latest release."""
    changes = []
    for plan in plans:
        current = (plan['version_name'], plan['version_code'])
        previous = released.get(plan['plugin'])
        if previous is None:
            change = 'new'
        elif current == previous:
            change = 'unchanged'
        elif current[1] > previous[1]:
            change = 'updated'
        else:
            raise ValueError(f'{plan["plugin"]} {current} must raise versionCode over released {previous}; reconcile manually')
        changes.append(dict(plan, change=change, released=list(previous) if previous else None))
    return dict(release=any(item['change'] != 'unchanged' for item in changes), plugins=changes)


def read_properties(text):
    return dict(line.split('=', 1) for line in text.splitlines() if '=' in line and not line.startswith('#'))


def plugin_version(properties, plugin):
    return properties[f'{plugin}VersionName'], int(properties[f'{plugin}VersionCode'])


def replace_property(text, key, value):
    content, count = re.subn(rf'(?m)^{re.escape(key)}=.*$', f'{key}={value}', text, count=1)
    if count != 1:
        raise ValueError(f'Missing {key} in {PROPERTIES}')
    return content


def github(path, missing_ok=False):
    headers = {'Accept': 'application/vnd.github+json', 'User-Agent': 'abox-plugin'}
    token = os.environ.get('GH_TOKEN') or os.environ.get('GITHUB_TOKEN')
    if token:
        headers['Authorization'] = 'Bearer ' + token
    request = urllib.request.Request('https://api.github.com/' + path, headers=headers)
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            return json.load(response)
    except urllib.error.HTTPError as error:
        if missing_ok and error.code == 404:
            return None
        raise


def releases(repository):
    result = []
    page = 1
    while True:
        batch = github(f'repos/{repository}/releases?per_page=100&page={page}')
        result.extend(batch)
        if len(batch) < 100:
            break
        page += 1
    return result


def latest_release(repository):
    """(tag, {plugin: (versionName, versionCode)}) of the latest published release, if any."""
    release = github(f'repos/{repository}/releases/latest', missing_ok=True) if repository else None
    if not release:
        return None, {}
    return release['tag_name'], released_versions(asset['name'] for asset in release['assets'])


def tag_commit(repository, tag):
    # Annotated release tags point to a tag object, not directly to a commit.
    obj = github(f'repos/{repository}/git/ref/tags/{urllib.parse.quote(tag, safe="")}')['object']
    while obj['type'] == 'tag':
        obj = github(f'repos/{repository}/git/tags/{obj["sha"]}')['object']
    if obj['type'] != 'commit':
        raise ValueError('Release tag must resolve to a commit')
    return obj['sha']


def current_plans(repo):
    properties = read_properties((repo / PROPERTIES).read_text(encoding='utf-8'))
    plans = []
    for plugin in PLUGINS:
        version_name, version_code = plugin_version(properties, plugin)
        plans.append(dict(plugin=plugin, update=False, tag=upstream_tag(plugin, version_name),
                          version_name=version_name, version_code=version_code))
    return plans


def check(repo, repository=None):
    plans = []
    for plan in current_plans(repo):
        latest = select_stable(plan['plugin'], releases(PLUGINS[plan['plugin']]['upstream']))
        plans.append(plan_update(plan['plugin'], plan['version_name'], plan['version_code'], latest))
    previous_tag, released = latest_release(repository)
    result = compare(plans, released)
    result.update(update=any(p['update'] for p in plans), previous_tag=previous_tag or '',
                  summary=', '.join(f'{p["plugin"]} {p["tag"]}' for p in plans if p['update']))
    return result


def go(module_dir, *args):
    print('+ go', ' '.join(args), flush=True)
    subprocess.run(['go', *args], cwd=module_dir, check=True)


def apply(repo, plan):
    path = repo / PROPERTIES
    text = path.read_text(encoding='utf-8')
    for item in plan['plugins']:
        if not item['update']:
            continue
        plugin, tag = item['plugin'], item['tag']
        spec = PLUGINS[plugin]
        module_dir = repo / plugin
        if 'fork' in spec:
            go(module_dir, 'mod', 'edit', f'-require={spec["module"]}@{tag}',
               f'-replace={spec["module"]}={spec["fork"]}@{tag}')
        else:
            # Xray tags lack the /vN module suffix, so Go only accepts the tag's
            # commit and pins it as a pseudo-version.
            commit = tag_commit(spec['upstream'], tag)
            go(module_dir, 'get', f'{spec["module"]}@{commit}')
            pinned = json.loads(subprocess.check_output(
                ['go', 'list', '-m', '-json', spec['module']], cwd=module_dir, text=True))['Version']
            if not pinned.endswith(commit[:12]):
                raise ValueError(f'{spec["module"]} pin {pinned} is not the {tag} commit')
        # go may raise the go directive when the new upstream needs a newer toolchain.
        go(module_dir, 'mod', 'tidy')
        text = replace_property(text, f'{plugin}VersionName', item['version_name'])
        text = replace_property(text, f'{plugin}VersionCode', str(item['version_code']))
    path.write_text(text, encoding='utf-8', newline='\n')


def release_notes(tag, result, previous_tag='', repository=''):
    lines = [f'## abox-plugin {tag}', '', '| Plugin | Version | Version code | Change |', '| --- | --- | --- | --- |']
    for item in result['plugins']:
        change = item['change']
        if change == 'updated':
            change = f'updated from {item["released"][0]} ({item["released"][1]})'
        lines.append(f'| {item["plugin"]}-plugin | {item["version_name"]} | {item["version_code"]} | {change} |')
    if previous_tag and repository:
        lines += ['', f'[Compare {previous_tag}...{tag}](https://github.com/{repository}/compare/{previous_tag}...{tag})']
    lines += ['', '### APK artifacts', '']
    lines += [f'- {asset_name(item["plugin"], item["version_name"], item["version_code"], abi)}'
              for item in result['plugins'] for abi in ABIS]
    return '\n'.join(lines) + '\n'


def write_outputs(path, values):
    with open(path, 'a', encoding='utf-8') as output:
        for key, value in values.items():
            if not isinstance(value, (dict, list)):
                output.write(f'{key}={str(value).lower() if isinstance(value, bool) else value}\n')


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--repository', help='Destination owner/repo, to compare with its latest published release')
    parser.add_argument('--apply', action='store_true', help='Apply the planned upstream pins and plugin versions')
    parser.add_argument('--plan', type=Path, help='Write the checked plan here, or read it with --apply to use the exact checked versions')
    parser.add_argument('--release-notes', type=Path, metavar='FILE',
                        help='Compare the checked-out versions with the latest release (no upstream check) and write release notes for --tag')
    parser.add_argument('--tag', help='With --release-notes, the tag of the release being published')
    parser.add_argument('--output', help='Append outputs to a GitHub Actions output file')
    args = parser.parse_args()
    repo = Path(__file__).resolve().parents[1]
    if args.release_notes:
        if not args.tag:
            parser.error('--release-notes needs --tag')
        previous_tag, released = latest_release(args.repository)
        result = compare(current_plans(repo), released)
        result['previous_tag'] = previous_tag or ''
        args.release_notes.write_text(release_notes(args.tag, result, previous_tag, args.repository or ''),
                                      encoding='utf-8')
    else:
        result = json.loads(args.plan.read_text()) if args.apply and args.plan else check(repo, args.repository)
        if args.plan and not args.apply:
            args.plan.write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')
        if args.apply:
            apply(repo, result)
    print(json.dumps(result))
    if args.output:
        write_outputs(args.output, result)


if __name__ == '__main__':
    main()
