import unittest

from assistant_kb_links import OUTLINE, SERIES, build_updates, render


class AssistantLinksTest(unittest.TestCase):
    def test_outline_and_sections_resolve_both_ways(self):
        docs = []
        for i, path in enumerate([OUTLINE, *sorted(SERIES.rglob('*.md'))]):
            title = path.read_text(encoding='utf-8').splitlines()[0].removeprefix('# ')
            if path != OUTLINE:
                title = '个人超级助理 ' + title
            docs.append({'id': str(i), 'title': title, 'file_type': 'manual'})

        manifest = {'knowledge_base_id': 'kb', 'documents': list(reversed(docs))}
        updates = build_updates(manifest, 'owner/project', 'a' * 40)
        by_id = {row['knowledge_id']: row['content'] for row in updates}
        self.assertEqual(len(by_id), len(docs))
        index_id = next(d['id'] for d in docs if d['title'].startswith('个人超级助理 00.00 '))
        prefix = '/platform/knowledge-bases/kb?knowledge_id='
        self.assertIn(f']({prefix}{index_id})', by_id['0'])
        for doc_id in by_id.keys() - {index_id}:
            self.assertIn(f']({prefix}{doc_id})', by_id[index_id])

        manifest['documents'].append(docs[0])
        with self.assertRaises(ValueError):
            build_updates(manifest, 'owner/project', 'a' * 40)
        manifest['documents'] = docs[1:]
        with self.assertRaises(ValueError):
            build_updates(manifest, 'owner/project', 'a' * 40)

    def test_code_external_and_source_links(self):
        unchanged = ('[外链](https://example.org) [站内](/platform) [章节](#part)\n'
                     '`[示例](sample.md)`\n```mermaid\n[说明](example.md)\n```\n')
        result = render(OUTLINE, unchanged + '[源码](../../LICENSE#L1)', {},
                        'https://github.com/example/project/{kind}/ref/{path}')
        self.assertEqual(result, unchanged + '[源码](https://github.com/example/project/blob/ref/LICENSE#L1)')


if __name__ == '__main__':
    unittest.main()
