import { useResourceRefresh } from '../realtime/refresh'
import type { ResourceRef } from '../gen/weknora/common/v1/resource_pb'
import { useResourceSync } from '../realtime/resource'
import { isNewerVersion, resourceVersion } from '../realtime/version'
import { isRequestCanceled, type WorkspaceContext } from '../utils/requestContext'
import { resolveSessionOrigin, type SessionForGrouping } from './sessionGrouping'
import {
  bucketHasMore,
  mergeBucketPage,
  prependSessionToWebBucket,
  type SidebarSessionBucket,
} from './sessionSidebarBuckets'

interface WebSessionList {
  bucket: () => SidebarSessionBucket
  query: (page: number, signal: AbortSignal) => Promise<{ rows: SessionForGrouping[]; total: number }>
  install: (bucket: SidebarSessionBucket) => void
  onDeleted: (id: string) => void
}

/** 每次进入账号和空间都重新创建。顺序和总数以该范围的 web 列表为准。 */
export function useWebSessionList(context: WorkspaceContext, list: WebSessionList) {
  // 会话 ID 不复用，删除后需拦截迟到的创建回执和旧分页。
  const deleted = new Set<string>()
  const scheduler = useResourceRefresh(context.signal, readPages)
  let firstPage = 1
  let connection: AbortSignal | undefined
  let targetPage = 1

  function initialize(signal: AbortSignal) {
    connection = signal
    scheduler.cancel()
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

  function shouldRefresh({ id, version }: ResourceRef) {
    if (deleted.has(id)) return false
    const row = list.bucket().items.find(item => item.id === id)
    return isNewerVersion(version, resourceVersion(row))
  }

  function changed(resource: ResourceRef) {
    if (shouldRefresh(resource)) return refresh()
  }

  function removed(resource: ResourceRef) {
    if (!shouldRefresh(resource)) return
    deleted.add(resource.id)
    list.onDeleted(resource.id)
    return refresh()
  }

  function createdLocally(row: SessionForGrouping) {
    if (context.signal.aborted || !isWebRow(row) || deleted.has(row.id)) return
    const bucket = list.bucket()
    const next = prependSessionToWebBucket(bucket, row)
    if (next === bucket) return
    list.install(next)
    return refresh()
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
        if (signal.aborted && !list.bucket().loaded) void refresh()
      }
    }
  }

  useResourceSync('session', { initialize, created: changed, updated: changed, deleted: removed })
  // 登录成功即可查询；实时连接稍后就绪时再校准一次。
  const initial = scheduler.running ?? refresh()
  return { initial, loadMore, refresh, createdLocally }
}
