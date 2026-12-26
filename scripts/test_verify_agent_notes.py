import json
import tempfile
import unittest
from pathlib import Path

from verify_agent_notes import MANIFEST, NOTES, RULES, check_note, verify


NOTE = '''# Agent Note: 示例

Status: implemented

## Problem
两端修改同一记录。

## Decision
比较字段。

## Alternatives considered
整行版本会让无关编辑冲突。

## Consequences
客户端需要保留旧值。
'''
NAME = 'architecture/2026-12-22-fields.md'


class AgentNotesTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name).resolve()
        for path in ['AGENTS.md', 'docs/AGENTS.md', *(NOTES / n for n in RULES)]:
            self.put(path, '# Rules\n')
        self.put(MANIFEST, '{}\n')
        self.base = {}

    def put(self, path, text):
        file = self.root / path
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(text, encoding='utf-8')
        return file

    def test_invalid_class_name_date_and_index(self):
        for name in ['INDEX.md', 'implemented/refactor/2026-12-22-x.md',
                     'other/' + NAME, 'implemented/architecture/2026-02-30-bad.md',
                     'implemented/architecture/2026-12-22-Invalid.md']:
            with self.subTest(name=name):
                file = self.put(NOTES / name, NOTE)
                with self.assertRaises(ValueError):
                    verify(self.root, self.base.get)
                file.unlink()
                while file.parent != self.root / NOTES and not any(file.parent.iterdir()):
                    file = file.parent
                    file.rmdir()

    def test_status_and_sections(self):
        check_note('implemented', NOTE)
        for text in [NOTE.replace('implemented', 'proposed'), NOTE + 'Status: implemented\n',
                     NOTE.replace('## Decision', '## Plan'), NOTE + '## Acceptance criteria\n',
                     NOTE.replace('比较字段。', ''), NOTE.replace('## Decision', '```\n## Decision\n```'),
                     NOTE + '## Problem\n重复', NOTE.replace('## Problem', '## Extra\n## Problem')]:
            with self.subTest(text=text), self.assertRaises(ValueError):
                check_note('implemented', text)
        rejected = NOTE.replace('implemented', 'rejected').replace('## Decision', '## Proposal')
        with self.assertRaises(ValueError):
            check_note('rejected', rejected)
        check_note('rejected', rejected.replace('rejected', 'rejected — 重复'))

    def test_active_links_and_moves(self):
        self.put(NOTES / 'implemented' / NAME, NOTE + '`[示例](absent.md)`\n')
        verify(self.root, self.base.get)
        self.put('docs/design/test.md', '[失效](../../.agents/notes/proposed/' + NAME + ')')
        with self.assertRaisesRegex(ValueError, '无效链接'):
            verify(self.root, self.base.get)
        self.put(NOTES / 'proposed' / NAME, NOTE)
        with self.assertRaisesRegex(ValueError, '同一笔记'):
            verify(self.root, self.base.get)

    def test_archive_only_seals_unchanged_implemented_note(self):
        original = NOTE + '[曾经存在的引用](gone.md)\n'
        snapshot = original.replace('Status: implemented', 'Status: implemented\nArchived: 2026-12-26')
        path = NOTES / 'archived' / NAME
        self.put(path, snapshot)
        with self.assertRaisesRegex(ValueError, '基线'):
            verify(self.root, self.base.get, write=True)
        self.base[NOTES / 'implemented' / NAME] = original
        self.put(path, snapshot + '改写')
        with self.assertRaisesRegex(ValueError, '改写正文'):
            verify(self.root, self.base.get, write=True)
        self.put(path, snapshot)
        with self.assertRaisesRegex(ValueError, '缺少封印'):
            verify(self.root, self.base.get)
        verify(self.root, self.base.get, write=True)
        verify(self.root, self.base.get)
        self.base = {MANIFEST: (self.root / MANIFEST).read_text(encoding='utf-8')}
        self.assertIn(NAME, json.loads(self.base[MANIFEST]))
        verify(self.root, self.base.get)
        self.put(path, snapshot + '改写')
        with self.assertRaisesRegex(ValueError, '封印不符'):
            verify(self.root, self.base.get, write=True)
        (self.root / path).unlink()
        with self.assertRaisesRegex(ValueError, '文件缺失'):
            verify(self.root, self.base.get)
        self.put(MANIFEST, '{}')
        with self.assertRaisesRegex(ValueError, '既有封印'):
            verify(self.root, self.base.get, write=True)
