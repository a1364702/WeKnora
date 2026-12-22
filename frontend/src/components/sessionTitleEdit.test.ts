import assert from 'node:assert/strict'
import test from 'node:test'

import { normalizeSessionTitleDraft, sessionTitleConflict } from './sessionTitleEdit.ts'

test('只从 409 的标题冲突里读取当前值，空标题也是有效值', () => {
  const error = { details: { conflicts: { title: { current: '' } } } }
  assert.equal(sessionTitleConflict({ $httpStatus: 409, error }), '')
  assert.equal(sessionTitleConflict({ status: 500, error }), undefined)
  assert.equal(sessionTitleConflict({ status: 409 }), undefined)
  const invalid = { details: { conflicts: { title: { current: null } } } }
  assert.equal(sessionTitleConflict({ status: 409, error: invalid }), undefined)
})

test('normalizeSessionTitleDraft trims whitespace and collapses inner runs', () => {
  assert.equal(normalizeSessionTitleDraft('  Quarterly   summary\t review  '), 'Quarterly summary review')
})

test('normalizeSessionTitleDraft rejects blank titles after trimming', () => {
  assert.equal(normalizeSessionTitleDraft(' \n\t '), '')
})

test('normalizeSessionTitleDraft caps long titles at 80 characters', () => {
  const input = 'x'.repeat(90)
  assert.equal(normalizeSessionTitleDraft(input), 'x'.repeat(80))
})
