import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import type { TestContext } from 'node:test'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import { compileScript, compileTemplate, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import ts from 'typescript'

export function change(operation: string, ids: Record<string, string[]> = {}) {
  return { operation, area: operation.split('.')[0], ids }
}

export async function flush() {
  await new Promise<void>(resolve => setImmediate(resolve))
  await vue.nextTick()
}

// 用内存树替代 DOM，只记录测试需要断言的文本、属性和节点关系。
type HostNode = {
  tag: string
  text: string
  props: Record<string, unknown>
  children: HostNode[]
  parent?: HostNode
}

const host = (tag: string, text = ''): HostNode => ({ tag, text, props: {}, children: [] })

export function fixture(
  t: TestContext,
  storage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'> = { getItem: () => null, setItem() {}, removeItem() {} },
  options: { clock?: number; globals?: Record<string, unknown>; tags?: Record<string, string> } = {},
) {
  t.mock.timers.enable({ apis: options.clock === undefined ? ['setTimeout'] : ['setTimeout', 'Date'], now: options.clock })
  const window = Object.assign(new EventTarget(), { innerHeight: 900, innerWidth: 1200, setTimeout, clearTimeout })
  const globals = {
    window, AbortController, AbortSignal, CustomEvent,
    setTimeout, clearTimeout, setInterval, clearInterval,
    localStorage: storage, sessionStorage: storage,
    requestAnimationFrame: (callback: () => void) => setTimeout(callback, 16),
    document: { documentElement: { clientHeight: 900 }, querySelector: () => null },
    Date, ...options.globals,
  }
  function evaluate(source: string, dependencies: Record<string, unknown>, fallback?: (name: string) => unknown) {
    const exports: any = {}
    runInNewContext(ts.transpileModule(source, {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    }).outputText, {
      exports, console, ...globals,
      require(name: string) {
        if (name in dependencies) return dependencies[name]
        if (fallback) return fallback(name)
        throw new Error(`Unexpected dependency: ${name}`)
      },
    })
    return exports
  }
  const dataChange = evaluate(readFileSync(new URL('../utils/assistantDataChange.ts', import.meta.url), 'utf8'), { vue })
  function remove(node: HostNode) {
    if (!node.parent) return
    const index = node.parent.children.indexOf(node)
    if (index >= 0) node.parent.children.splice(index, 1)
    node.parent = undefined
  }
  const renderer = vue.createRenderer<HostNode, HostNode>({
    createElement: tag => host(tag),
    createText: text => host('#text', text),
    createComment: () => host('#comment'),
    insert(node, parent, anchor) {
      // Vue 用 insert 实现移动；先从旧父节点解绑，再按锚点插入。
      if (node === anchor) return
      remove(node)
      const index = anchor ? parent.children.indexOf(anchor) : parent.children.length
      assert.ok(index >= 0, '插入锚点必须属于目标父节点')
      node.parent = parent
      parent.children.splice(index, 0, node)
    },
    remove,
    setElementText(node, text) {
      for (const child of node.children) child.parent = undefined
      node.text = text
      node.children = []
    },
    setText(node, text) { node.text = text },
    patchProp(node, key, _previous, value) { node.props[key] = value },
    parentNode: node => node.parent ?? null,
    nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1] ?? null,
  })
  function mount(component: any, props = {}) {
    component.render ??= () => null
    const app = renderer.createApp(component, props)
    for (const [name, tag] of Object.entries(options.tags ?? {})) {
      // 保留默认插槽，组件属性和事件通过 Vue 的透传机制落到宿主节点。
      app.component(name, vue.defineComponent({
        setup: (_props, { slots }) => () => vue.h(tag, slots.default?.()),
      }))
    }
    const root = host('root')
    const vm: any = app.mount(root)
    function find(predicate: (node: HostNode) => boolean, node = root): HostNode | undefined {
      if (predicate(node)) return node
      for (const child of node.children) {
        const match = find(predicate, child)
        if (match) return match
      }
    }
    let mounted = true
    const close = () => { if (mounted) { mounted = false; app.unmount() } }
    t.after(close)
    return { vm, close, find }
  }
  function component(file: URL, dependencies: Record<string, unknown>, props = {}, render = false) {
    const filename = fileURLToPath(file)
    const { descriptor, errors } = parse(readFileSync(file, 'utf8'), { filename })
    assert.deepEqual(errors, [], `${filename}：组件解析失败`)
    const id = 'vue-fixture'
    const script = compileScript(descriptor, { id })
    // 仅在测试中暴露 setup 绑定，不要求生产组件用 defineExpose 公开内部状态。
    const source = script.content
      .replace('__expose();', '')
      .replace('return __returned__', '__expose(__returned__); return __returned__')
    const require = createRequire(file)
    const compiled = evaluate(source, {
      vue, '@/utils/assistantDataChange': dataChange, ...dependencies,
    }, name => {
      if (name.endsWith('.vue')) {
        // 未显式模拟的子组件用空渲染；标记为 ES 模块，避免默认导出被包装两次。
        return { __esModule: true, default: { render: () => null } }
      }
      if (name.startsWith('.')) return require(name)
      assert.fail(`Unexpected component dependency: ${name}`)
    })
    if (render) {
      assert.ok(descriptor.template, `${filename}：渲染测试需要组件模板`)
      const template = compileTemplate({
        id, filename, source: descriptor.template.content,
        compilerOptions: { bindingMetadata: script.bindings, expressionPlugins: ['typescript'] },
      })
      assert.deepEqual(template.errors, [], `${filename}：组件模板编译失败`)
      compiled.default.render = evaluate(template.code, { vue }).render
    }
    return mount(compiled.default, props)
  }
  return { window, evaluate, mount, component, dataChange, emit: dataChange.emitAssistantDataChange }
}
