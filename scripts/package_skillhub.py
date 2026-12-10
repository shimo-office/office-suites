#!/usr/bin/env python3
"""Build usable SkillHub and WorkBuddy packages without embedding CLI binaries."""
import argparse
import io
import json
from pathlib import Path
import posixpath
import re
from urllib.parse import quote, unquote, urlsplit
import zipfile

ROOT = Path(__file__).resolve().parents[1]
REFERENCES = ('docs/install.md', 'docs/scenarios.md', 'docs/cli-reference.md',
              'SECURITY.md', 'docs/phase3-commands.md',
              'docs/phase3-document-commands.md', 'docs/phase3-slide-commands.md',
              'docs/phase3-form-commands.md', 'docs/sheet-formulas.md')
REFERENCE_PATHS = {name: 'references/' + Path(name).name for name in REFERENCES}
# Ships with the package so the first run can report its own state offline
# instead of failing with "command not found".
SELFCHECK = 'docs/agent/selfcheck.py'
# Local preview of a sheet write: standard library only, no network, no account.
PLAN = 'docs/agent/plan.py'

# WorkBuddy reserves skill names across the whole platform, not per account or
# per marketplace. The author's personal account already owns "shimo-net-cli",
# and the platform neither migrates assets between subjects nor releases a
# retired name, so the WorkBuddy build ships under its own slug. SkillHub and
# every other consumer keep the original name.
WORKBUDDY_NAME = 'shimo-net-cli-ent'


def local_links(text, source_path, destination, version):
    """Keep bundled references local; pin other repository links to the release."""
    def replace(match):
        label, target = match.groups()
        url = urlsplit(target)
        github_prefix = 'https://github.com/shimo-office/office-suites/blob/main/'
        if target.startswith(github_prefix):
            repository_path = unquote(url.path.split('/blob/main/', 1)[1])
        elif url.scheme or target.startswith(('#', '//')):
            return match.group(0)
        else:
            repository_path = posixpath.normpath(posixpath.join(posixpath.dirname(source_path), unquote(url.path)))
        suffix = ('?' + url.query if url.query else '') + ('#' + url.fragment if url.fragment else '')
        if repository_path in REFERENCE_PATHS:
            path = posixpath.relpath(REFERENCE_PATHS[repository_path], posixpath.dirname(destination) or '.')
            return f'{label}({path}{suffix})'
        return f'{label}(https://github.com/shimo-office/office-suites/blob/v{version}/{quote(repository_path, safe="/")}{suffix})'
    return re.sub(r'(!?\[[^\]\n]*\])\(([^)\s]+)\)', replace, text)


def scalar(header, key):
    # The maintained source uses plain single-line metadata. Fail closed on
    # duplicates or unsupported YAML syntax rather than guessing its meaning.
    matches = re.findall(r'^' + re.escape(key) + r': ([^\r\n]+)$', header, re.M)
    if len(matches) != 1 or matches[0].startswith(('"', "'", '|', '>')):
        raise ValueError(f'{key} must occur once as a plain single-line value')
    return matches[0]


PLAIN_SCALAR_START = ('"', "'", '[', '{', '|', '>', '&', '*', '!', '%', '@', '`')


def validate_header(header):
    """Fail before upload on YAML that readers reject with a mapping error.

    A plain scalar containing ": " is parsed as a nested mapping, which the
    marketplace reports as "mapping values are not allowed in this context".
    Line numbers match the platform report, where the first metadata line is 1.
    """
    for index, line in enumerate(header.split('\n'), start=1):
        if not line.strip() or line.lstrip().startswith('#'):
            continue
        stripped = line.lstrip()
        if len(stripped) != len(line):
            if not stripped.startswith('- '):
                raise ValueError(f'frontmatter line {index}: unsupported indentation')
            key, value = 'list item', stripped[2:]
        else:
            match = re.fullmatch(r'([A-Za-z_][\w-]*):(?: (.*))?', line)
            if not match:
                raise ValueError(f'frontmatter line {index}: expected "key: value"')
            key, value = match.group(1), match.group(2) or ''
        value = value.strip()
        if not value or value.startswith(PLAIN_SCALAR_START):
            continue
        if ': ' in value or value.endswith(':'):
            raise ValueError(f'frontmatter line {index}: {key} needs quotes; '
                             'an unquoted colon ends the scalar')


def build(root, out_dir, tag=None, target='skillhub'):
    source = (root / 'docs/agent/SKILL.md').read_text(encoding='utf-8')
    if not source.startswith('---\n') or '\n---\n' not in source[4:]:
        raise ValueError('SKILL.md requires YAML frontmatter')
    header = source[4:].split('\n---\n', 1)[0]
    name, version = scalar(header, 'name'), scalar(header, 'version')
    if not re.fullmatch(r'[a-z0-9]+(?:-[a-z0-9]+)*', name) or not 2 <= len(name) <= 128:
        raise ValueError('invalid skill slug')
    # Skill and CLI versions stay in lockstep: the marketplace compares the skill
    # version, and the launcher pins the same release tag for its downloads.
    if not re.fullmatch(r'(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)', version):
        raise ValueError('invalid stable release version')
    if tag is not None and tag != 'v' + version:
        raise ValueError('release tag does not match SKILL.md version')
    if target not in ('skillhub', 'workbuddy'):
        raise ValueError('unknown marketplace')
    # The slug inside SKILL.md, the top-level directory and the asset filename
    # must agree, so the WorkBuddy rewrite happens before the header is rebuilt.
    package_name = WORKBUDDY_NAME if target == 'workbuddy' else name
    if not re.fullmatch(r'[a-z0-9]+(?:-[a-z0-9]+)*', package_name) or not 2 <= len(package_name) <= 128:
        raise ValueError('invalid packaged skill slug')
    extra = {'license': 'Proprietary', 'homepage': 'https://github.com/shimo-office/office-suites'}
    if target == 'skillhub':
        extra.update({'slug': name, 'displayName': scalar(header, 'display_name'),
                      'summary': scalar(header, 'description')})
    for key in extra:
        if re.search(r'^' + re.escape(key) + r'\s*:', header, re.M):
            raise ValueError(f'{key} already exists; reconcile packaging metadata')
    body_source = source[4:]
    if package_name != name:
        body_source, rewritten = re.subn(r'^name: [^\r\n]+$', f'name: {package_name}',
                                         body_source, count=1, flags=re.M)
        if rewritten != 1:
            raise ValueError('failed to rewrite the packaged skill name')
    skill = '---\n' + ''.join(f'{key}: {json.dumps(value, ensure_ascii=False)}\n'
                             for key, value in extra.items()) + body_source
    skill_header, body = skill.split('\n---\n', 1)
    # Validate what the marketplace will parse, after metadata injection.
    validate_header(skill_header.split('\n', 1)[1])
    skill = skill_header + '\n---\n' + body
    skill = local_links(skill, 'docs/agent/SKILL.md', 'SKILL.md', version)
    # Explicit allowlist: never zip the checkout, credentials, or build outputs.
    # Commands are documented, not shipped: the marketplace scans packaged
    # scripts, and a downloader that fetches and executes a remote binary both
    # trips that scan and cannot work in an offline sandbox.
    files = {'SKILL.md': skill.encode('utf-8'),
             'LICENSE.md': (root / 'LICENSE').read_bytes(),
             'scripts/selfcheck.py': (root / SELFCHECK).read_bytes(),
             'scripts/plan.py': (root / PLAN).read_bytes()}
    for path, destination in REFERENCE_PATHS.items():
        files[destination] = local_links((root / path).read_text(encoding='utf-8'),
                                         path, destination, version).encode('utf-8')
    limit = 3_000_000 if target == 'workbuddy' else 10_000_000
    if len(files) > 200 or sum(map(len, files.values())) > limit:
        raise ValueError('marketplace package file count or expanded size exceeded')
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, 'w', compression=zipfile.ZIP_DEFLATED) as z:
        for filename, data in files.items():
            # Marketplaces require a single top-level {skill-name}/ directory.
            entry = zipfile.ZipInfo(f'{package_name}/{filename}', date_time=(1980, 1, 1, 0, 0, 0))
            entry.compress_type = zipfile.ZIP_DEFLATED
            entry.create_system = 3
            entry.external_attr = (0o100755 if filename.endswith('.sh') else 0o100644) << 16
            z.writestr(entry, data)
    if len(buffer.getvalue()) > limit:
        raise ValueError('marketplace ZIP size exceeded')
    out_dir.mkdir(parents=True, exist_ok=True)
    archive = out_dir / f'{package_name}-v{version}-{target}.zip'
    archive.write_bytes(buffer.getvalue())
    return archive


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--out-dir', type=Path, default=ROOT / 'dist')
    parser.add_argument('--tag', help='Require this release tag to match the skill version')
    parser.add_argument('--target', choices=['skillhub', 'workbuddy', 'both'], default='both')
    args = parser.parse_args()
    try:
        for target in (('skillhub', 'workbuddy') if args.target == 'both' else (args.target,)):
            print(build(ROOT, args.out_dir, args.tag, target))
    except (ValueError, OSError) as error:
        parser.exit(1, f'{error}\n')


if __name__ == '__main__':
    main()
