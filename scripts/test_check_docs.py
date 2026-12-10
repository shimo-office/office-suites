import tempfile
import subprocess
import shutil
import os
import sys
import unittest
from unittest import mock
from pathlib import Path

from check_docs import link_errors, tracking_errors, main, skill_version_errors, ROOT


class SkillVersionChecks(unittest.TestCase):
    def write_repo(self, root, cli, skill, redirect=None):
        (root / 'cli').mkdir()
        (root / 'docs/agent').mkdir(parents=True)
        (root / 'cli/main.go').write_text(f'const version = "{cli}"\n', encoding='utf-8')
        (root / 'docs/agent/SKILL.md').write_text(f'---\nversion: {skill}\n---\n', encoding='utf-8')
        if redirect is not None:
            (root / 'cli/SKILL.md').write_text(f'---\nversion: {redirect}\n---\n', encoding='utf-8')

    def test_matching_skill_and_redirect_pass(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_repo(root, '1.2.3', '1.2.3', '1.2.3')
            self.assertEqual(skill_version_errors(root), [])

    def test_stale_redirect_version_fails(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_repo(root, '1.2.3', '1.2.3', '1.2.2')
            self.assertEqual(skill_version_errors(root),
                             ['cli/SKILL.md declares 1.2.2, CLI is 1.2.3'])

    def test_skill_version_must_match_cli(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_repo(root, '1.2.3', '1.2.2')
            self.assertEqual(skill_version_errors(root), ['skill and CLI versions differ'])


class LinkChecks(unittest.TestCase):
    def test_checks_local_html_links_and_responsive_images(self):
        with tempfile.TemporaryDirectory() as directory:
            page = Path(directory) / 'README.md'
            page.write_text('<a href="missing.md">English</a>\n'
                            '<img src="missing.svg" alt="Workflow" />\n'
                            '<source srcset="small.svg 480w, large.svg 960w" />\n')
            self.assertEqual(len(link_errors(page)), 4)

    def test_html_links_ignore_remote_urls_anchors_and_code(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'guide.md').write_text('# Guide')
            page = root / 'README.md'
            page.write_text('<a href="guide.md#guide">Guide</a>\n'
                            '<a href="#local">Local</a>\n'
                            '<img src="https://example.org/badge.svg" />\n'
                            '```html\n<img src="example.svg" />\n```\n')
            self.assertEqual(link_errors(page), [])

    def test_docs_check_under_non_utf8_process_locale(self):
        env = {**os.environ, 'LC_ALL': 'C', 'PYTHONUTF8': '0', 'PYTHONCOERCECLOCALE': '0'}
        result = subprocess.run([sys.executable, str(ROOT / 'scripts/check_docs.py')],
                                cwd=ROOT, env=env, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr.decode('utf-8', errors='replace'))

    def test_ascii_filesystem_restarts_before_reading_chinese_paths(self):
        # macOS keeps a UTF-8 filesystem codec even under LC_ALL=C; force the
        # Linux startup branch without pretending the document paths are ASCII.
        script = (
            "import sys; from unittest import mock; import check_docs; "
            "sys.getfilesystemencoding = lambda: 'ascii'; "
            "check_docs.check = mock.Mock(side_effect=AssertionError('must restart before reading paths')); "
            "raise SystemExit(check_docs.main())"
        )
        env = {**os.environ, 'PYTHONUTF8': '0'}
        result = subprocess.run([sys.executable, '-X', 'utf8=0', '-c', script],
                                cwd=ROOT / 'scripts', env=env, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr.decode('utf-8', errors='replace'))
        self.assertIn(b'Documentation checks passed:', result.stdout)

    def test_utf8_restart_preserves_arguments_and_failure_exit(self):
        with mock.patch('check_docs.sys.getfilesystemencoding', return_value='ascii'), \
                mock.patch('check_docs.sys.flags') as flags, \
                mock.patch('check_docs.sys.argv', ['check_docs.py', '--example']), \
                mock.patch('check_docs.subprocess.call', return_value=7) as launch, \
                mock.patch('check_docs.check', side_effect=AssertionError('must restart first')):
            flags.utf8_mode = 0
            self.assertEqual(main(), 7)
        launch.assert_called_once_with(
            [sys.executable, '-X', 'utf8', str(ROOT / 'scripts/check_docs.py'), '--example'])

    def test_utf8_restart_cannot_loop_when_codec_remains_invalid(self):
        with mock.patch('check_docs.sys.getfilesystemencoding', return_value='ascii'), \
                mock.patch('check_docs.sys.flags') as flags, \
                mock.patch('check_docs.subprocess.call') as launch, \
                mock.patch('check_docs.sys.stderr'), \
                mock.patch('check_docs.check', side_effect=AssertionError('must not read paths')):
            flags.utf8_mode = 1
            self.assertEqual(main(), 1)
        launch.assert_not_called()

    def test_git_visibility_distinguishes_private_root_from_docs(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            subprocess.run(['git', 'init', '-q', str(root)], check=True)
            (root / '.gitignore').write_text('internal/\n')
            paths = ['docs/internal/capabilities.json']
            self.assertEqual(len(tracking_errors(root, paths)), 1)
            (root / '.gitignore').write_text('/internal/\n')
            self.assertEqual(tracking_errors(root, paths), [])
            self.assertEqual(len(tracking_errors(root, ['internal/private.json'])), 1)

    @unittest.skipUnless(os.name == 'posix' and shutil.which('bash'), 'POSIX installer block')
    def test_dsh_install_copies_canonical_skill_to_discovery_path(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / '.dsh').mkdir()
            script = (ROOT / 'install.command').read_text(encoding='utf-8')
            block = script.split('if [ -d "$HOME/.dsh" ]; then', 1)[1].split('\nfi', 1)[0]
            block = block.replace('$HOME', directory).replace('$DIR', str(ROOT))
            result = subprocess.run(['bash', '-ec', block], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((root / '.dsh/skills/shimo-net-cli/SKILL.md').read_bytes(),
                             (ROOT / 'docs/agent/SKILL.md').read_bytes())

    def test_reports_missing_relative_target(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            page = root / 'README.md'
            page.write_text('[Guide](docs/missing.md)')
            self.assertEqual(len(link_errors(page)), 1)

    def test_encoded_filename_and_anchor(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'My Guide.md').write_text('# Intro')
            page = root / 'README.md'
            page.write_text('[Guide](My%20Guide.md#intro)')
            self.assertEqual(link_errors(page), [])

    def test_ignores_external_links_and_code_examples(self):
        with tempfile.TemporaryDirectory() as directory:
            page = Path(directory) / 'README.md'
            page.write_text('[Web](https://example.org/a) [Mail](mailto:a@example.org)\n```md\n[Example](not-real.md)\n```\n')
            self.assertEqual(link_errors(page), [])

    def test_checks_reference_links_and_images(self):
        with tempfile.TemporaryDirectory() as directory:
            page = Path(directory) / 'README.md'
            page.write_text('![proof](missing.png)\n[guide][ref]\n[ref]: missing.md\n')
            self.assertEqual(len(link_errors(page)), 2)


if __name__ == '__main__':
    unittest.main()
