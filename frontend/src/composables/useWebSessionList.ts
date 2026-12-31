import { onScopeDispose } from 'vue'
import {
  SessionDeletedSchema,
  SessionInfoKeySchema,
  type SessionDeleted,
  type SessionInfoKey,
} from '../gen/weknora/session/v1/session_pb'
import { realtime } from '../realtime/dispatcher'
import { useInvalidation } from '../realtime/invalidation'
import { useResourceRefresh } from '../realtime/refresh'
import { isNewerVersion, resourceVersion } from '../realtime/version'
import { isRequestCanceled, type WorkspaceContext } from '../utils/requestContext'
import { resolveSessionOrigin, type SessionForGrouping } from '../components/sessionGrouping'
import type { SessionMutationPatch } from '../components/sessionMutations'
import {
  bucketHasMore,
  mergeBucketPage,
  prependSessionToWebBucket,
  type SidebarSessionBucket,
} from '../components/sessionSidebarBuckets'
import { usePageRecovery } from './usePageRecovery'

interface WebSessionList {
  bucket: () => SidebarSessionBucket
  query: (page: number, signal: AbortSignal) => Promise<{ rows: SessionForGrouping[]; total: number }>
  install: (bucket: SidebarSessionBucket) => void
  /** 每个确认删除的 ID 只交给侧栏一次，由侧栏区分本机导航与远端提示。 */
  onDeleted: (ids: ReadonlySet<string>, local: boolean) => void
}

/** 每次进入账号和空间都重新创建。顺序和总数以该范围的 web 列表为准。 */
export function useWebSessionList(context: WorkspaceContext, list: WebSessionList) {
  // 会话 ID 不复用，删除后需拦截迟到的创建回执和旧分页。
  const deleted = new Set<string>()
  const deleting = new Map<string, number>()
  const deferredDeletes = new Set<string>()
  // 侧栏一次只允许一个批删。全删在途时，未加载页的删除也等同一份回执。
  let deletingAll = false
  // 只合并当前回查已覆盖的正版本，不能把收到通知当作已经读到该版本。
  const refreshing = new Map<string, bigint>()
  const scheduler = useResourceRefresh(context.signal, readPages)
  let firstPage = 1
  let connection: AbortSignal | undefined
  let lastReadyAt = 0
  let targetPage = 1

  function initialize(signal: AbortSignal) {
    if (context.signal.aborted) return
    connection = signal
    lastReadyAt = Date.now()
    scheduler.cancel()
    refreshing.clear()
    return refresh()
  }

  function isWebRow(row: SessionForGrouping) {
    return (
      !row.kind &&
      resolveSessionOrigin(row).kind === 'web' &&
      (!row.tenant_id || row.tenant_id === context.tenantId) &&
      (!row.user_id || row.user_id === context.userId)
    )
  }

  function shouldRefresh(id: string, version: bigint) {
    if (context.signal.aborted || deleted.has(id)) return false
    const row = list.bucket().items.find(item => item.id === id)
    return isNewerVersion(version, resourceVersion(row))
  }

  function refreshVersion(id: string, version: bigint) {
    if (!isNewerVersion(version, refreshing.get(id) ?? 0n)) return scheduler.running
    if (version > 0n) refreshing.set(id, version)
    return refresh()
  }

  function invalidate({ sessionId }: SessionInfoKey, version: bigint) {
    if (sessionId.trim() && shouldRefresh(sessionId, version)) return refreshVersion(sessionId, version)
  }

  function removed({ key, version }: SessionDeleted) {
    const id = key?.sessionId
    if (!connection || connection.aborted || !id?.trim() || !shouldRefresh(id, version)) return
    deleted.add(id)
    // 回声可能早于 HTTP 回执。先拦截旧页，等请求结束再决定提示和导航。
    if (deletingAll || deleting.has(id)) {
      deferredDeletes.add(id)
      return
    }
    list.onDeleted(new Set([id]), false)
    return refresh()
  }

  /** 单删和批删可能同时命中同一行，失败时不能提前释放其他请求的回声。 */
  function beginDeletion(targets: readonly string[] | 'all') {
    if (targets === 'all') {
      deletingAll = true
      return
    }
    for (const id of targets) deleting.set(id, (deleting.get(id) ?? 0) + 1)
  }

  /** 请求范围只用于释放等待；只有实际提交的 ID 能触发本机导航。旧服务缺回执时仅校准。 */
  function finishDeletion(targets: readonly string[] | 'all', committed: readonly string[] | undefined) {
    if (context.signal.aborted) return
    if (targets === 'all') {
      deletingAll = false
    } else {
      for (const id of targets) {
        const pending = (deleting.get(id) ?? 0) - 1
        if (pending > 0) deleting.set(id, pending)
        else deleting.delete(id)
      }
    }

    const local = new Set<string>()
    for (const id of committed ?? []) {
      if (!deferredDeletes.delete(id) && deleted.has(id)) continue
      deleted.add(id)
      local.add(id)
    }
    // 不在回执内的推送仍是独立的远端删除，不能归因于本机请求。
    const remote = new Set<string>()
    if (!deletingAll) {
      for (const id of deferredDeletes) {
        if (deleting.has(id)) continue
        deferredDeletes.delete(id)
        remote.add(id)
      }
    }
    if (local.size) list.onDeleted(local, true)
    if (remote.size) list.onDeleted(remote, false)
    if (!local.size && !remote.size && committed !== undefined) return
    return refresh()
  }

  function createdLocally(row: SessionForGrouping) {
    if (context.signal.aborted || !isWebRow(row) || deleted.has(row.id)) return
    const bucket = list.bucket()
    const next = prependSessionToWebBucket(bucket, row)
    const version = resourceVersion(row)
    if (next === bucket && version > 0n) return
    if (next !== bucket) list.install(next)
    return refreshVersion(row.id, version)
  }

  /** 回执可先显示新标题，但顺序仍由列表确定；无版本的置顶、冲突和流式提示只回查。 */
  function updatedLocally(id: string, patch?: SessionMutationPatch) {
    const version = resourceVersion(patch)
    if (!shouldRefresh(id, version)) return
    if (version > 0n) {
      const bucket = list.bucket()
      const row = bucket.items.find(item => item.id === id)
      if (row) {
        Object.assign(row, patch, patch?.title ? { isNoTitle: false } : {})
        list.install(bucket)
      }
    }
    return refreshVersion(id, version)
  }

  function loadMore() {
    const bucket = list.bucket()
    if (scheduler.running || !bucketHasMore(bucket)) return scheduler.running
    targetPage = bucket.page + 1
    firstPage = targetPage
    return scheduler.refresh()
  }

  function refresh() {
    targetPage = Math.max(targetPage, list.bucket().page)
    // 变化可能移动整页边界，直接作废旧的续页请求。
    if (firstPage > 1) scheduler.cancel()
    firstPage = 1
    return scheduler.refresh()
  }

  async function readPages(lifetime: AbortSignal, stale: () => boolean) {
    const signal = connection && !connection.aborted ? AbortSignal.any([connection, lifetime]) : lifetime
    const bucket = list.bucket()
    bucket.loading = firstPage > 1 || !bucket.loaded

    try {
      const previous = new Map(bucket.items.map(row => [row.id, row]))
      let next = firstPage === 1 ? { ...bucket, items: [] } : bucket

      for (let page = firstPage; page <= targetPage; page++) {
        const result = await list.query(page, signal)
        if (signal.aborted || stale()) return

        const rows = result.rows
          .filter(isWebRow)
          .filter(row => !deleted.has(row.id))
          .map(row => {
            const old = previous.get(row.id)
            return old && resourceVersion(old) > resourceVersion(row) ? old : row
          })

        next = mergeBucketPage(next, rows, result.total, page)
        if (!bucketHasMore(next) || !result.rows.length) break
      }

      targetPage = next.page
      list.install(next)
    } catch (error: any) {
      if (signal.aborted || isRequestCanceled(error)) return

      if (error?.status === 401 || error?.status === 403) {
        list.install({ ...list.bucket(), items: [], page: 0, total: 0, loaded: true, loading: false })
      } else {
        console.warn('读取网页会话列表失败', error)
      }
    } finally {
      if (!lifetime.aborted) {
        firstPage = 1
        list.bucket().loading = false

        if (!stale()) {
          refreshing.clear()
          if (signal.aborted) void refresh()
        }
      }
    }
  }

  useInvalidation(SessionInfoKeySchema, { initialize, invalidate })
  usePageRecovery(() => {
    // 唤醒只补查漏收的变化，避开在途续页和同一次恢复引起的连接初始化。
    if (context.signal.aborted || scheduler.running) return
    if (connection && !connection.aborted && Date.now() - lastReadyAt < 1_000) return
    void refresh()
  })
  // 删除事实不等待初始化，避免旧分页先把该行放回列表。
  onScopeDispose(realtime.on(SessionDeletedSchema, removed))
  // 登录成功即可查询；实时连接稍后就绪时再校准一次。
  const initial = scheduler.running ?? refresh()
  return {
    initial, loadMore, refresh, createdLocally, updatedLocally, beginDeletion, finishDeletion,
    isDeleted: (id: string) => deleted.has(id),
  }
}
