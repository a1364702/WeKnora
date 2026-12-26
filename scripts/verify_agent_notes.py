#!/usr/bin/env python3
"""检查活跃决策笔记及其引用，以 Git 基线保护归档。默认只读。"""

import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
from datetime import date
from pathlib import Path
from urllib.parse import unquote

from assistant_kb_links import LINK, ROOT

NOTES = Path('.agents/notes')
MANIFEST = NOTES / 'archived/manifest.json'
CLASSES = {'architecture', 'feature', 'bug-fix', 'simplification', 'process', 'testing'}
SECTIONS = {
    'proposed': ['Problem', 'Proposal', 'Alternatives considered', 'Acceptance criteria', 'Risks'],
    'implemented': ['Problem', 'Decision', 'Alternatives considered', 'Consequences'],
    'rejected': ['Problem', 'Proposal', 'Alternatives considered'],
}
RULES = {'README.md', 'AGENTS.md', 'implemented/AGENTS.md', 'archived/AGENTS.md'}
NAME = re.compile(r'(\d{4}-\d{2}-\d{2})-[a-z0-9]+(?:-[a-z0-9]+)*\.md')


def check_note(state, text):
    """只把正文中的二级标题视为章节，示例代码不能补足缺失的章节。"""
    lines = text.splitlines()
    if (len(lines) < 5 or not re.fullmatch(r'# Agent Note: \S.*', lines[0])
            or lines[1] or lines[3]):
        raise ValueError('标题或状态行前后的空行不符合模板')
    status = r'rejected — \S.*' if state == 'rejected' else state
    if not re.fullmatch('Status: ' + status, lines[2]):
        raise ValueError('状态与目录不符，或未注明拒绝理由')
    body = re.sub(r'^ {0,3}(`{3,}|~{3,})[^\n]*\n.*?^ {0,3}\1[ \t]*$', '', text, flags=re.M | re.S)
    if len(re.findall(r'^Status:', body, re.M)) != 1 or re.search(r'^Archived:', body, re.M):
        raise ValueError('活跃笔记只能有一个状态且不能包含归档日期')
    parts = re.split(r'^##[ \t]+(.+?)[ \t]*$', body, flags=re.M)
    titles = parts[1::2]
    required = SECTIONS[state]
    if titles[:1] != ['Problem'] or [t for t in titles if t in required] != required:
        raise ValueError('缺失、重复或顺序错误的必需章节：' + ', '.join(required))
    forbidden = {'proposal', 'plan', 'migration plan', 'acceptance criteria'}
    if state == 'implemented' and {t.casefold() for t in titles} & forbidden:
        raise ValueError('已实施笔记不能保留提案或计划章节')
    for title, content in zip(titles, parts[2::2]):
        if title in required and not content.strip():
            raise ValueError(f'空章节：{title}')


def check_links(root, path, errors):
    # 与知识库导出使用同一行内链接语法，跳过示例和归档快照。
    fence = None
    for number, line in enumerate(path.read_text(encoding='utf-8').splitlines(), 1):
        if fence:
            if line.strip().startswith(fence) and not line.strip().strip(fence[0]):
                fence = None
        elif opening := re.match(r' {0,3}(`{3,}|~{3,})', line):
            fence = opening[1]
        else:
            for match in LINK.finditer(line):
                href = match['href']
                if not href or re.match(r'[/#]|[\w+.-]+:', href):
                    continue
                target = (path.parent / unquote(href.partition('#')[0])).resolve()
                if not target.is_relative_to(root) or not target.exists():
                    errors.append(f'{path.relative_to(root)}:{number}: 无效链接 {href}')
    if fence:
        errors.append(f'{path.relative_to(root)}: 代码围栏未闭合')


def baseline(root, revision):
    """只读已解析的 Git 提交；不能把无效基线当成首次引入笔记。"""
    def git(*args):
        return subprocess.check_output(['git', *args], cwd=root).decode('utf-8')

    commit = git('rev-parse', '--verify', '--end-of-options', revision + '^{commit}').strip()
    files = set(git('ls-tree', '-r', '--name-only', commit, '--', NOTES.as_posix()).splitlines())

    def read(path):
        return git('show', f'{commit}:{path.as_posix()}') if path.as_posix() in files else None

    return read


def check_archive(root, files, read_base, write):
    """先核实旧封印和新快照来源；所有检查通过后才允许追加。"""
    path = root / MANIFEST
    existing = json.loads(path.read_text(encoding='utf-8'))
    previous = json.loads(read_base(MANIFEST) or '{}')
    if not isinstance(existing, dict) or not isinstance(previous, dict):
        raise ValueError('归档清单必须是路径到 SHA-256 的映射')
    for name, digest in previous.items():
        if name not in existing or existing[name] != digest:
            raise ValueError(f'{name}: 不得移除或替换既有封印')
    if missing := existing.keys() - files.keys():
        raise ValueError(f'归档文件缺失：{sorted(missing)}')

    additions = {}
    for name, file in files.items():
        text = file.read_text(encoding='utf-8')
        digest = hashlib.sha256(text.encode('utf-8')).hexdigest()
        if name in existing and existing[name] != digest:
            raise ValueError(f'{name}: 封印不符，不能覆盖')
        if name in previous:
            continue
        source = NOTES / 'implemented' / name
        original = read_base(source)
        if not original or (root / source).exists():
            raise ValueError(f'{name}: 只能移动基线中已实施的笔记')
        header = re.match(r'^# Agent Note: [^\n]+\n\nStatus: implemented\nArchived: (\d{4}-\d{2}-\d{2})\n', text)
        if not header or date.fromisoformat(header[1]) < date.fromisoformat(file.name[:10]):
            raise ValueError(f'{name}: 归档状态或日期无效')
        if text.replace(f'Archived: {header[1]}\n', '', 1) != original.replace('\r\n', '\n'):
            raise ValueError(f'{name}: 归档只能插入日期，不能改写正文')
        if name not in existing:
            additions[name] = digest
    if additions:
        if not write:
            raise ValueError('新增归档缺少封印，核对后使用 --write')
        path.write_text(json.dumps({**existing, **additions}, indent=2) + '\n', encoding='utf-8', newline='\n')


def verify(root, read_base, write=False):
    tree = root / NOTES
    if tree.is_symlink() or tree.parent.is_symlink():
        raise ValueError('笔记目录不接受符号链接')
    errors, archives, names = [], {}, set()
    sources = [root / 'AGENTS.md', root / 'docs/AGENTS.md', *(root / '.agents/skills').glob('*/SKILL.md')]
    sources.extend((root / 'docs/design/personal-assistant').rglob('*.md'))
    sources.extend((root / 'docs/design').glob('*.md'))
    sources.extend(tree / name for name in sorted(RULES))
    for path in sorted(tree.rglob('*')):
        rel = path.relative_to(tree)
        if path.is_symlink():
            errors.append(f'{rel}: 笔记目录不接受符号链接')
            continue
        if rel.as_posix() in RULES or path == root / MANIFEST:
            continue
        state, *rest = rel.parts
        if state not in SECTIONS and state != 'archived':
            errors.append(f'{rel}: 非法生命周期或集中索引')
            continue
        if rest and rest[0] not in CLASSES:
            errors.append(f'{rel}: 未知分类')
            continue
        if path.is_dir() and len(rest) < 2:
            continue
        if len(rest) != 2 or not path.is_file() or not NAME.fullmatch(path.name):
            errors.append(f'{rel}: 使用 分类/YYYY-MM-DD-topic.md')
            continue
        if path.name in names:
            errors.append(f'{rel}: 同一笔记不能同时存在于多个目录')
        names.add(path.name)
        try:
            date.fromisoformat(path.name[:10])
            if state == 'archived':
                archives['/'.join(rest)] = path
            else:
                check_note(state, path.read_text(encoding='utf-8'))
                sources.append(path)
        except ValueError as exc:
            errors.append(f'{rel}: {exc}')
    for path in sources:
        check_links(root, path, errors)
    if errors:
        raise ValueError('\n'.join(errors))
    check_archive(root, archives, read_base, write)
    return f'Agent Notes: {len(names) - len(archives)} active, {len(archives)} archived; {len(sources)} Markdown files checked.'


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--base', default=os.getenv('NOTES_BASE', 'HEAD'), help='归档比较基线，默认 HEAD')
    parser.add_argument('--write', action='store_true', help='只为新增归档追加封印')
    args = parser.parse_args()
    try:
        print(verify(ROOT, baseline(ROOT, args.base), args.write))
    except (OSError, ValueError, subprocess.CalledProcessError) as exc:
        sys.exit(str(exc))
