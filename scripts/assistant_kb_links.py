#!/usr/bin/env python3
"""将个人超级助理系列的仓库链接转换为知识库链接，输出待核对的更新内容。"""

import argparse
import json
import re
import sys
from pathlib import Path
from urllib.parse import quote, unquote

ROOT = Path(__file__).resolve().parents[1]
SERIES = ROOT / "docs/design/personal-assistant"
OUTLINE = SERIES.parent / "personal-super-assistant.md"

# 只转换系列中使用的行内链接，保留围栏代码、行内代码和图片示例。
LINK = re.compile(r"(?P<code>`+).*?(?P=code)|(?<!!)\[[^\]\n]*\]\((?P<href>[^\s()]+)\)")


def render(source, content, routes, github):
    def replace(match):
        href = match['href']
        if not href or href.startswith(('/', '#')) or re.match(r'^[\w+.-]+:', href):
            return match[0]
        path, separator, anchor = href.partition('#')
        target = (source.parent / unquote(path)).resolve(strict=True)
        if target in routes:
            dest = routes[target]
        else:
            if target.is_relative_to(SERIES) or target == OUTLINE:
                raise ValueError(f'未收录的分册：{target}')
            kind = 'tree' if target.is_dir() else 'blob'
            dest = github.format(kind=kind, path=quote(target.relative_to(ROOT).as_posix()))
        return match[0].replace(f']({href})', f']({dest}{separator}{anchor})')

    lines = []
    fence = None
    for line in content.splitlines(keepends=True):
        if fence:
            closing = line.strip()
            if closing.startswith(fence) and not closing.strip(fence[0]):
                fence = None
        elif opening := re.match(r' {0,3}(`{3,}|~{3,})', line):
            fence = opening[1]
        else:
            line = LINK.sub(replace, line)
        lines.append(line)
    return ''.join(lines)


def build_updates(manifest, repo, commit):
    """按完整标题绑定已有手工文档；目录不完整或标题不唯一时停止生成。"""
    kb = quote(manifest['knowledge_base_id'], safe='')
    if not kb or not re.fullmatch(r'[\w.-]+/[\w.-]+', repo) or not re.fullmatch(r'[0-9a-f]{40}', commit):
        raise ValueError('请提供知识库 ID、GitHub 所有者/仓库名和已推送的完整提交号')

    github = f'https://github.com/{repo}/{{kind}}/{commit}/{{path}}'
    routes, sources = {}, {}
    for source in [OUTLINE, *sorted(SERIES.rglob('*.md'))]:
        content = source.read_text(encoding='utf-8').strip()
        title = content.splitlines()[0].removeprefix('# ')
        if source != OUTLINE:
            title = '个人超级助理 ' + title
        matches = [d for d in manifest['documents'] if d['title'] == title]
        if len(matches) != 1 or matches[0]['file_type'] != 'manual':
            raise ValueError(f'需要唯一的手工文档：{title}')
        doc_id = matches[0]['id']
        if not doc_id or doc_id in sources:
            raise ValueError(f'文档 ID 缺失或重复：{title}')
        routes[source] = f'/platform/knowledge-bases/{kb}?knowledge_id={quote(doc_id, safe="")}'
        sources[doc_id] = (source, content)

    return [
        {'knowledge_id': doc_id, 'content': render(source, content, routes, github)}
        for doc_id, (source, content) in sources.items()
    ]


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('manifest', type=Path, help='合并所有分页的 list_documents JSON，保存在仓库外')
    parser.add_argument('--repo', required=True, help='GitHub 所有者/仓库名')
    parser.add_argument('--commit', required=True, help='已推送的 40 位提交号')
    args = parser.parse_args()
    listing = json.loads(args.manifest.read_text(encoding='utf-8-sig'))
    updates = build_updates(listing, args.repo, args.commit)
    sys.stdout.buffer.write(json.dumps(updates, ensure_ascii=False, indent=2).encode('utf-8'))
