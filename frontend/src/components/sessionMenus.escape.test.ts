import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import {
  cloneVNode,
  createRenderer,
  defineComponent,
  h,
  markRaw,
  nextTick,
  ref,
  shallowReactive,
} from 'vue'
import type { Change } from '../types/change'
import { flush } from '../test-utils/vueFixture'
import { isRequestCanceled } from '../utils/requestContext'
import { sessionTitleConflict, type SessionTitleDraft } from './sessionTitleEdit'

const require = createRequire(import.meta.url)
const menu = readFileSync(new URL('./menu.vue', import.meta.url), 'utf8')
const handler = menu.slice(menu.indexOf('const renameSessionTitle = '), menu.indexOf('const togglePin = '))
const renameHandler = ts.transpileModule(`${handler}\nrenameSessionTitle`, {
  compilerOptions: { target: ts.ScriptTarget.ES2022 },
}).outputText

type Host = {
  tag: string
  text: string
  value?: string
  props: Record<string, any>
  children: Host[]
  parent: Host | null
  focus(): void
  select(): void
  addEventListener(type: string, handler: EventListener): void
}

function compileComponent(name: string) {
  const { descriptor } = parse(readFileSync(new URL(`./${name}.vue`, import.meta.url), 'utf8'))
  return ts.transpileModule(compileScript(descriptor, {
    id: 'session-menu-escape-test', inlineTemplate: true,
  }).content, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText
}

const conflictComponent = compileComponent('SessionTitleConflict')

function fixture(name: 'ChatHeader' | 'SessionSidebarRow') {
  const workspace = new AbortController()
  const auth = shallowReactive({ workspaceContext: { signal: workspace.signal } })
  const session = shallowReactive({ id: 'session-1', path: '/chat/session-1', title: 'Original title', isNoTitle: false })
  const deleted = ref(false)
  const events: string[] = []
  const changes: Change<string>[] = []
  const failures: unknown[] = []
  const renameSession = async (_id: string, change: Change<string>) => {
    changes.push({ ...change })
    if (failures.length) throw failures.shift()
  }
  const MessagePlugin = {
    success: () => events.push('success'),
    error: () => events.push('error'),
  }
  const t = (key: string, values?: Record<string, string>) => values ? JSON.stringify(values) : key
  const exports: any = {}
  runInNewContext(compileComponent(name), {
    exports, console,
    require(module: string) {
      if (module === 'vue') return require('vue')
      if (module === 'vue-i18n') return { useI18n: () => ({ t }) }
      if (module === 'tdesign-vue-next') return { MessagePlugin }
      if (module === '@/stores/auth') return { useAuthStore: () => auth }
      if (module === '@/utils/requestContext') return { isRequestCanceled }
      if (module === './sessionMutations') {
        return {
          removeSession: async () => events.push('delete'),
          renameSession,
        }
      }
      if (module.endsWith('useSessionTitleMotion')) return { useSessionTitleMotion() {} }
      if (module.endsWith('deploymentCapabilities')) {
        return { useDeploymentCapabilitiesStore: () => ({ isSupported: () => false }) }
      }
      if (module === './sessionTitleEdit') return require('./sessionTitleEdit.ts')
      if (module === './SessionTitleConflict.vue') {
        const component = {}
        runInNewContext(conflictComponent, {
          exports: component,
          require: (id: string) => id === 'vue-i18n' ? { useI18n: () => ({ t }) } : require(id),
        })
        return component
      }
      if (module === '@/utils/hostWorkspace') return require('../utils/hostWorkspace.ts')
      if (module.startsWith('@/api/') || module.startsWith('@/utils/')) return {}
      throw new Error(`Unexpected import: ${module}`)
    },
  })

  let activeElement: Host | null = null
  const node = (tag = '', text = ''): Host => markRaw<Host>({
    tag, text, props: {}, children: [], parent: null,
    focus() { activeElement = this }, select() {},
    addEventListener(type, handler) { this.props[type] = handler },
  })
  const renderer = createRenderer<Host, Host>({
    createElement: tag => node(tag), createText: text => node('#text', text), createComment: () => node('#comment'),
    insert(child, parent, anchor) {
      if (child.parent) child.parent.children.splice(child.parent.children.indexOf(child), 1)
      child.parent = parent
      const index = anchor ? parent.children.indexOf(anchor) : -1
      if (index < 0) parent.children.push(child)
      else parent.children.splice(index, 0, child)
    },
    remove(child) {
      if (child.parent) child.parent.children.splice(child.parent.children.indexOf(child), 1)
      child.parent = null
    },
    setElementText(el, text) { el.text = text; el.children = [] },
    setText(el, text) { el.text = text },
    patchProp(el, key, _old, value) { el.props[key] = value },
    parentNode: el => el.parent,
    nextSibling: el => el.parent?.children[el.parent.children.indexOf(el) + 1] || null,
  })
  const Popup = defineComponent({
    props: { visible: Boolean }, emits: ['update:visible'],
    setup(props, { emit, slots }) {
      return () => h('popup', [
        cloneVNode(slots.default!()[0], { onClick: () => emit('update:visible', !props.visible) }),
        props.visible ? slots.content?.() : null,
      ])
    },
  })
  const titleDrafts = ref<Record<string, SessionTitleDraft | undefined>>({})
  const renameSessionTitle = runInNewContext(renameHandler, {
    titleDrafts, renameSession, sessionTitleConflict, isRequestCanceled, MessagePlugin, t, bucketRequestToken: 1,
  })
  const app = renderer.createApp(() => name === 'ChatHeader'
    ? h(exports.default, { session, deleted: deleted.value, onDelete: () => events.push('delete') })
    : h(exports.default, {
      item: session,
      batchMode: false, activePath: '', selectedIds: [],
      menuOptions: [
        { value: 'rename', content: 'Rename' },
        { value: 'clearMessages', content: 'Clear' },
        { value: 'delete', content: 'Delete' },
      ],
      draft: titleDrafts.value[session.id],
      'onUpdate:draft': (draft: SessionTitleDraft) => { titleDrafts.value[session.id] = draft },
      onMenuClick: () => events.push('menu-click'),
      onRenameSubmit: (change: Change<string>) => renameSessionTitle(session.id, change),
    }))
  app.component('t-popup', Popup)
  app.component('t-dialog', defineComponent({ render() { return h('dialog', this.$slots.default?.()) } }))
  for (const name of ['t-icon', 't-loading', 't-checkbox', 'router-link']) app.component(name, { render: () => null })
  const root = node('root')
  app.mount(root)
  const descendants = (el: Host): Host[] => [el, ...el.children.flatMap(descendants)]
  const find = (predicate: (el: Host) => boolean) => {
    const el = descendants(root).find(predicate)
    assert.ok(el, 'expected control to be rendered')
    return el
  }
  const text = (el: Host): string => el.text + el.children.map(text).join('')
  const trigger = () => find(el => el.tag === 'button' && el.props['aria-label'] === 'chatHeader.moreActions')
  const click = async (el: Host) => {
    const event = { stopPropagation() {} }
    for (const handler of [el.props.onClick].flat()) handler?.(event)
    await nextTick()
  }
  const keydown = async (target: Host, key = 'Escape') => {
    let stopped = false
    const event = {
      key, defaultPrevented: false,
      preventDefault() { this.defaultPrevented = true },
      stopPropagation() { stopped = true },
    }
    for (let el: Host | null = target; el && !stopped; el = el.parent) {
      for (const handler of [el.props.onKeydown].flat()) handler?.(event)
    }
    await nextTick()
    return event
  }
  const switchWorkspace = () => {
    workspace.abort()
    auth.workspaceContext = { signal: new AbortController().signal }
    titleDrafts.value = {}
  }
  const edit = async () => {
    if (name === 'ChatHeader') {
      find(el => el.tag === 'h1').props.onDblclick()
      await nextTick()
    } else {
      await click(trigger())
      await click(find(el => el.tag === 'button' && text(el) === 'Rename'))
    }
    return find(el => el.tag === 'input')
  }
  return {
    root,
    session,
    deleted,
    find,
    text,
    trigger,
    click,
    keydown,
    events,
    changes,
    failures,
    edit,
    switchWorkspace,
    activeElement: () => activeElement,
    dispose: () => app.unmount(),
  }
}

function typeTitle(input: Host, title: string) {
  input.value = title
  input.props.input({ target: input })
}

function conflict(current: string) {
  return { status: 409, error: { details: { conflicts: { title: { current } } } } }
}

test('远端删除后退出页头改名，不提交失焦草稿，保留原始标题', async t => {
  const f = fixture('ChatHeader')
  t.after(f.dispose)
  const input = await f.edit()
  typeTitle(input, '未提交的标题')
  f.deleted.value = true
  await nextTick()
  input.props.onBlur()
  f.find(el => el.tag === 'h1').props.onDblclick()
  await flush()
  assert.equal(f.trigger().props.disabled, true)
  assert.equal(f.text(f.find(el => el.tag === 'h1')), 'Original title')
  assert.deepEqual(f.changes, [])
})

for (const name of ['ChatHeader', 'SessionSidebarRow'] as const) {
  test(`${name}：原标题按编辑时的完整值提交，远端变化不会让未改动的草稿提交`, async t => {
    const f = fixture(name)
    t.after(f.dispose)
    const first = await f.edit()
    const original = '  ' + '长标题  '.repeat(32)
    f.session.title = original
    first.props.onBlur()
    await nextTick()
    assert.deepEqual(f.changes, [])

    const input = await f.edit()
    assert.equal(input.value, original)
    f.session.title = '远端标题'
    typeTitle(input, ' 我的   标题 ')
    input.parent!.props.onSubmit({ preventDefault() {} })
    input.props.onBlur()
    await flush()
    assert.deepEqual(f.changes, [{ old: original, new: '我的 标题' }])
    assert.deepEqual(f.events, ['success'])
  })

  test(`${name}：空标题编辑保留草稿，连续冲突各自确认后才覆盖`, async t => {
    const f = fixture(name)
    t.after(f.dispose)
    f.session.title = name === 'ChatHeader' ? '' : 'menu.newSession'
    f.session.isNoTitle = true
    const input = await f.edit()
    assert.equal(input.value, '')
    f.failures.push(conflict('新标题'), conflict(''))
    typeTitle(input, '草稿')
    input.props.onBlur()
    await flush()
    for (const [i, current] of ['新标题', ''].entries()) {
      const dialog = f.find(el => el.tag === 'dialog')
      assert.deepEqual(JSON.parse(f.text(dialog)), { current, draft: '草稿' })
      input.props.onBlur()
      input.parent!.props.onSubmit({ preventDefault() {} })
      assert.equal(f.changes.length, i + 1)
      dialog.props.onConfirm()
      await flush()
    }
    assert.deepEqual(f.changes, ['', '新标题', ''].map(old => ({ old, new: '草稿' })))
    assert.deepEqual(f.events, ['success'])
  })

  test(`${name}：取消冲突直接使用当前标题，旧空间的确认失效`, async t => {
    const f = fixture(name)
    t.after(f.dispose)
    f.failures.push(conflict('当前标题'), conflict('下一标题'))
    const first = await f.edit()
    f.session.title = '编辑期间的标题'
    typeTitle(first, '草稿')
    first.props.onBlur()
    await flush()
    f.find(el => el.tag === 'dialog').props.onClose()
    await nextTick()
    const second = await f.edit()
    assert.equal(second.value, '当前标题')
    typeTitle(second, '新草稿')
    second.props.onBlur()
    await flush()
    const dialog = f.find(el => el.tag === 'dialog')
    f.switchWorkspace()
    dialog.props.onConfirm()
    assert.deepEqual(f.changes, [{ old: 'Original title', new: '草稿' }, { old: '当前标题', new: '新草稿' }])
    assert.deepEqual(f.events, [])
  })

  test(`${name}：切换空间后，原确认按钮不能删除会话`, async t => {
    const f = fixture(name)
    t.after(f.dispose)
    await f.click(f.trigger())
    await f.click(
      f.find(el =>
        el.tag === 'button' &&
        f.text(el) === (name === 'ChatHeader' ? 'chatHeader.deleteSession' : 'Delete'),
      ),
    )
    const confirm = f.find(el => el.tag === 'button' && f.text(el) === 'common.delete')

    f.switchWorkspace()
    await f.click(confirm)
    assert.deepEqual(f.events, [])
  })

  test(`${name}: Escape on the trigger or a menu action closes the popup and restores focus`, async t => {
    const f = fixture(name)
    t.after(f.dispose)
    for (const location of ['trigger', 'action']) {
      await f.click(f.trigger())
      assert.equal(f.trigger().props['aria-expanded'], true)
      const target = location === 'trigger' ? f.trigger() : f.find(el => el.tag === 'button' && el.props.class?.includes('card-menu-item'))
      target.focus()
      const event = await f.keydown(target)
      assert.equal(event.defaultPrevented, true)
      assert.equal(f.trigger().props['aria-expanded'], false)
      assert.ok(f.activeElement() === f.trigger(), 'focus returns to the menu trigger')
    }
    assert.deepEqual(f.events, [])
  })

  test(`${name}: cancelling delete with Escape returns to normal actions on reopening`, async t => {
    const f = fixture(name)
    t.after(f.dispose)
    await f.click(f.trigger())
    await f.click(f.find(el => el.tag === 'button' && f.text(el) === (name === 'ChatHeader' ? 'chatHeader.deleteSession' : 'Delete')))
    const confirm = f.find(el => el.tag === 'button' && f.text(el) === 'common.delete')
    confirm.focus()
    await f.keydown(confirm)
    assert.ok(f.activeElement() === f.trigger(), 'focus returns to the menu trigger')
    await f.click(f.trigger())
    f.find(el => el.tag === 'button' && f.text(el) === (name === 'ChatHeader' ? 'menu.renameSession' : 'Rename'))
    assert.deepEqual(f.events, [])
  })

  test(`${name}: other keys leave the menu open and Escape keeps title-edit cancellation`, async t => {
    const f = fixture(name)
    t.after(f.dispose)
    assert.equal((await f.keydown(f.trigger())).defaultPrevented, false)
    await f.click(f.trigger())
    const action = f.find(el => el.tag === 'button' && f.text(el) === (name === 'ChatHeader' ? 'menu.renameSession' : 'Rename'))
    assert.equal((await f.keydown(action, 'ArrowDown')).defaultPrevented, false)
    assert.equal(f.trigger().props['aria-expanded'], true)
    await f.click(action)
    const input = f.find(el => el.tag === 'input')
    await f.keydown(input)
    f.find(el => el.tag === (name === 'ChatHeader' ? 'h1' : 'span') && f.text(el) === 'Original title')
    assert.deepEqual(f.events, [])
  })
}
