# Copyright 2026, Asterisk4Magisk contributors
# SPDX-License-Identifier: GPL-3.0

"""Offline regression tests for the plugin upstream updater."""
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import check_upstream as updater

PROPERTIES = (
    '#Plugin\n'
    'sudokuVersionName=v1.14.3-sudoku.0.5.2.0\n'
    'sudokuVersionCode=3\n'
    'vlessVersionName=v26.11.9-android.2\n'
    'vlessVersionCode=7\n'
    '#Kotlin\n'
    'kotlin.code.style=official\n'
)


def assets(versions):
    return [updater.asset_name(plugin, name, code, abi)
            for plugin, (name, code) in versions.items() for abi in updater.ABIS]


class VersionTests(unittest.TestCase):
    def test_xray_stable_releases_exclude_previews(self):
        releases = [{'tag_name': tag} for tag in ['v26.9.30', 'v26.11.9', 'v26.10.31', 'v1.8.24-beta', 'v026.1.1']]
        releases += [{'tag_name': 'v26.12.1', 'prerelease': True}, {'tag_name': 'v26.12.2', 'draft': True}]
        self.assertEqual(updater.select_stable('vless', releases), 'v26.11.9')

    def test_sudoku_orders_sing_box_then_sudoku_then_rebuild(self):
        tags = ['v1.14.2-sudoku.0.5.2', 'v1.14.3-sudoku.0.5.2.0', 'v1.13.2-sudoku.0.3.3-r1',
                'v1.14.3-sudoku.0.5.1.9', 'v1.13.0-alpha.34']
        self.assertEqual(updater.select_stable('sudoku', [{'tag_name': tag} for tag in tags]), 'v1.14.3-sudoku.0.5.2.0')
        self.assertLess(updater.version('sudoku', 'v1.13.2-sudoku.0.3.3'),
                        updater.version('sudoku', 'v1.13.2-sudoku.0.3.3-r1'))
        self.assertLess(updater.version('sudoku', 'v1.14.2-sudoku.0.5.2'),
                        updater.version('sudoku', 'v1.14.3-sudoku.0.5.1'))

    def test_version_names_build_one_upstream_tag(self):
        self.assertEqual(updater.upstream_tag('vless', 'v26.11.9-android.3'), 'v26.11.9')
        self.assertEqual(updater.upstream_tag('sudoku', 'v1.14.3-sudoku.0.5.2.0-android.1'), 'v1.14.3-sudoku.0.5.2.0')
        for plugin, name in [('vless', 'v26.11.9-android.0'), ('vless', 'v1.14.3-sudoku.0.5.2.0'), ('sudoku', 'v26.11.9'),
                             ('vless', '26.11.9'), ('sudoku', '1.14.3-sudoku.0.5.2.0')]:
            with self.assertRaises(ValueError):
                updater.upstream_tag(plugin, name)


class PlanTests(unittest.TestCase):
    def test_newer_upstream_resets_revision_and_bumps_code(self):
        plan = updater.plan_update('vless', 'v26.11.9-android.2', 7, 'v26.11.20')
        self.assertEqual(plan, dict(plugin='vless', update=True, tag='v26.11.20',
                                    version_name='v26.11.20', version_code=8))

    def test_same_or_older_upstream_keeps_the_plugin_version(self):
        for latest in ['v26.11.9', 'v26.10.31']:
            plan = updater.plan_update('vless', 'v26.11.9-android.2', 7, latest)
            self.assertEqual((plan['update'], plan['version_name'], plan['version_code']),
                             (False, 'v26.11.9-android.2', 7))

    def test_released_versions_come_from_asset_names(self):
        names = assets({'sudoku': ('v1.14.3-sudoku.0.5.2.0', 3), 'vless': ('v26.11.9-android.2', 7)})
        self.assertEqual(updater.released_versions(names + ['notes.txt']),
                         {'sudoku': ('v1.14.3-sudoku.0.5.2.0', 3), 'vless': ('v26.11.9-android.2', 7)})
        with self.assertRaises(ValueError):
            updater.released_versions(names + [updater.asset_name('vless', 'v26.11.9', 6, 'x86')])

    def test_release_is_due_only_when_a_plugin_changed(self):
        plans = [updater.plan_update('sudoku', 'v1.14.3-sudoku.0.5.2.0', 3, 'v1.14.3-sudoku.0.5.2.0'),
                 updater.plan_update('vless', 'v26.11.9', 7, 'v26.11.20')]
        result = updater.compare(plans, {'sudoku': ('v1.14.3-sudoku.0.5.2.0', 3), 'vless': ('v26.11.9', 7)})
        self.assertTrue(result['release'])
        self.assertEqual([p['change'] for p in result['plugins']], ['unchanged', 'updated'])
        same = updater.compare(plans[:1], {'sudoku': ('v1.14.3-sudoku.0.5.2.0', 3)})
        self.assertFalse(same['release'])
        first = updater.compare(plans[:1], {})
        self.assertEqual((first['release'], first['plugins'][0]['change']), (True, 'new'))

    def test_a_change_without_a_higher_code_fails(self):
        plan = updater.plan_update('vless', 'v26.11.9-android.1', 7, 'v26.11.9')
        with self.assertRaises(ValueError):
            updater.compare([plan], {'vless': ('v26.11.9', 7)})
        with self.assertRaises(ValueError):
            updater.compare([plan], {'vless': ('v26.11.9-android.2', 8)})

    def test_release_notes_list_versions_and_assets(self):
        plans = [updater.plan_update('sudoku', 'v1.14.3-sudoku.0.5.2.0', 3, 'v1.14.3-sudoku.0.5.2.0'),
                 updater.plan_update('vless', 'v26.11.20', 8, 'v26.11.20')]
        result = updater.compare(plans, {'sudoku': ('v1.14.3-sudoku.0.5.2.0', 3), 'vless': ('v26.11.9', 7)})
        notes = updater.release_notes('202611201230', result, '202611110000', 'owner/abox-plugin')
        self.assertIn('| sudoku-plugin | v1.14.3-sudoku.0.5.2.0 | 3 | unchanged |', notes)
        self.assertIn('| vless-plugin | v26.11.20 | 8 | updated from v26.11.9 (7) |', notes)
        self.assertIn('compare/202611110000...202611201230', notes)
        self.assertIn('- vless-plugin_v26.11.20-8-universal.apk', notes)


class ApplyTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.repo = Path(self.temporary.name).resolve()
        (self.repo / 'android').mkdir()
        (self.repo / updater.PROPERTIES).write_text(PROPERTIES, encoding='utf-8')

    def properties(self):
        return (self.repo / updater.PROPERTIES).read_text(encoding='utf-8')

    def test_current_plans_read_both_plugins(self):
        self.assertEqual([(p['plugin'], p['tag'], p['version_code']) for p in updater.current_plans(self.repo)],
                         [('sudoku', 'v1.14.3-sudoku.0.5.2.0', 3), ('vless', 'v26.11.9', 7)])

    def test_apply_updates_only_changed_plugins(self):
        plan = dict(plugins=[
            dict(plugin='sudoku', update=True, tag='v1.14.4-sudoku.0.5.3',
                 version_name='v1.14.4-sudoku.0.5.3', version_code=4),
            dict(plugin='vless', update=False, tag='v26.11.9',
                 version_name='v26.11.9-android.2', version_code=7),
        ])
        calls = []
        with patch.object(updater, 'go', lambda module_dir, *args: calls.append((module_dir.name, args))):
            updater.apply(self.repo, plan)
        self.assertEqual(calls, [
            ('sudoku', ('mod', 'edit', '-require=github.com/sagernet/sing-box@v1.14.4-sudoku.0.5.3',
                        '-replace=github.com/sagernet/sing-box=github.com/SUDOKU-ASCII/sudoku-sing-box@v1.14.4-sudoku.0.5.3')),
            ('sudoku', ('mod', 'tidy')),
        ])
        self.assertIn('sudokuVersionName=v1.14.4-sudoku.0.5.3\nsudokuVersionCode=4\n', self.properties())
        self.assertIn('vlessVersionName=v26.11.9-android.2\nvlessVersionCode=7\n', self.properties())
        self.assertTrue(self.properties().endswith('kotlin.code.style=official\n'))

    def test_apply_pins_xray_by_tag_commit(self):
        commit = 'abcdef123456' + '0' * 28
        plan = dict(plugins=[dict(plugin='vless', update=True, tag='v26.11.20',
                                  version_name='v26.11.20', version_code=8)])
        calls = []
        listed = lambda *_, **__: '{"Version": "v1.260327.1-0.20261120000000-abcdef123456"}'
        with patch.object(updater, 'go', lambda module_dir, *args: calls.append(args)), \
                patch.object(updater, 'tag_commit', lambda repository, tag: commit), \
                patch.object(subprocess, 'check_output', listed):
            updater.apply(self.repo, plan)
        self.assertEqual(calls, [('get', f'github.com/xtls/xray-core@{commit}'), ('mod', 'tidy')])
        self.assertIn('vlessVersionName=v26.11.20\nvlessVersionCode=8\n', self.properties())

    def test_apply_rejects_a_pin_from_another_commit(self):
        plan = dict(plugins=[dict(plugin='vless', update=True, tag='v26.11.20',
                                  version_name='v26.11.20', version_code=8)])
        listed = lambda *_, **__: '{"Version": "v1.260327.1-0.20261120000000-999999999999"}'
        with patch.object(updater, 'go', lambda *_: None), \
                patch.object(updater, 'tag_commit', lambda repository, tag: 'a' * 40), \
                patch.object(subprocess, 'check_output', listed):
            with self.assertRaises(ValueError):
                updater.apply(self.repo, plan)
        self.assertIn('vlessVersionName=v26.11.9-android.2\n', self.properties())


if __name__ == '__main__':
    unittest.main()
