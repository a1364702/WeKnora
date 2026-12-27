// OpenAI-style sidebar: channel folders (IM / embed) + flat/date-grouped chats,
// each bucket paginates independently via the API `source` param.

import { resourceVersion } from '../realtime/version'
import type { SessionForGrouping } from './sessionGrouping'

export const SIDEBAR_BUCKET_PAGE_SIZE = 30

export type SidebarBucketKind = 'web' | 'im' | 'embed' | 'api'

export interface SidebarSessionBucket {
  key: string
  apiSource: string
  label: string
  kind: SidebarBucketKind
  platform?: string
  page: number
  total: number
  items: SessionForGrouping[]
  loaded: boolean
  loading: boolean
  /** 已通过轻量 count 探测（page_size=1），用于隐藏无会话的渠道文件夹 */
  countKnown: boolean
}

export interface BucketDefinition {
  key: string
  apiSource: string
  label: string
  kind: SidebarBucketKind
  platform?: string
}

export function createEmptyBucket(def: BucketDefinition): SidebarSessionBucket {
  return {
    ...def,
    page: 0,
    total: 0,
    items: [],
    loaded: false,
    loading: false,
    countKnown: false,
  }
}

export function bucketHasMore(bucket: SidebarSessionBucket): boolean {
  return bucket.items.length < bucket.total
}

export function bucketVisible(bucket: SidebarSessionBucket): boolean {
  if (!isChannelBucket(bucket)) return true
  if (!bucket.countKnown) return false
  return bucket.total > 0
}

export function applyBucketCountProbe(
  bucket: SidebarSessionBucket,
  total: number,
): SidebarSessionBucket {
  return { ...bucket, total, countKnown: true }
}

export function isChannelBucket(bucket: SidebarSessionBucket): boolean {
  return bucket.kind === 'im' || bucket.kind === 'embed' || bucket.kind === 'api'
}

export function isChannelBucketKey(key: string): boolean {
  return key.startsWith('im:') || key.startsWith('embed:') || key === API_SESSION_BUCKET_KEY
}

// API_SESSION_BUCKET_KEY is the admin-only bucket that lists every API-key
// session in the tenant. IM and embed folders are also admin-only; they are
// probed for a count first and only surfaced when they have sessions.
export const API_SESSION_BUCKET_KEY = 'api'

export function buildBucketDefinitions(
  imPlatforms: string[],
  embedChannels: Record<string, string>,
  labels: {
    web: string
    imPlatform: (platform: string) => string
    embedChannel: (name: string) => string
    api: string
  },
  options: { includeAdminChannelBuckets?: boolean } = {},
): BucketDefinition[] {
  const includeChannels = options.includeAdminChannelBuckets ?? false
  const imDefs = includeChannels
    ? imPlatforms.map((platform) => ({
        key: `im:${platform}`,
        apiSource: platform,
        label: labels.imPlatform(platform),
        kind: 'im' as const,
        platform,
      }))
    : []
  const embedDefs = includeChannels
    ? Object.entries(embedChannels).map(([id, name]) => ({
        key: `embed:${id}`,
        apiSource: `embed:${id}`,
        label: labels.embedChannel(name || id.slice(0, 8)),
        kind: 'embed' as const,
      }))
    : []
  const apiDefs: BucketDefinition[] = includeChannels
    ? [
        {
          key: API_SESSION_BUCKET_KEY,
          apiSource: API_SESSION_BUCKET_KEY,
          label: labels.api,
          kind: 'api' as const,
        },
      ]
    : []
  return [
    ...imDefs,
    ...embedDefs,
    ...apiDefs,
    {
      key: 'web',
      apiSource: 'web',
      label: labels.web,
      kind: 'web',
    },
  ]
}

export function mergeBucketPage(
  bucket: SidebarSessionBucket,
  rows: SessionForGrouping[],
  total: number,
  page: number,
): SidebarSessionBucket {
  const positions = new Map(bucket.items.map((s, index) => [s.id, index]))
  const merged = [...bucket.items]
  for (const row of rows) {
    const index = positions.get(row.id)
    if (index === undefined) {
      positions.set(row.id, merged.length)
      merged.push(row)
    } else if (resourceVersion(row) > resourceVersion(merged[index])) {
      merged[index] = row
    }
  }
  return {
    ...bucket,
    page,
    total,
    items: merged,
    loaded: true,
    loading: false,
  }
}

export function flattenBucketItems(
  buckets: Record<string, SidebarSessionBucket>,
  order: string[],
): SessionForGrouping[] {
  const out: SessionForGrouping[] = []
  const seen = new Set<string>()
  for (const key of order) {
    const bucket = buckets[key]
    if (!bucket) continue
    for (const item of bucket.items) {
      if (seen.has(item.id)) continue
      seen.add(item.id)
      out.push(item)
    }
  }
  return out
}

export function prependSessionToWebBucket(
  bucket: SidebarSessionBucket,
  session: SessionForGrouping,
): SidebarSessionBucket {
  const existing = bucket.items.find((row) => row.id === session.id)
  if (existing) {
    if (resourceVersion(existing) >= resourceVersion(session)) return bucket
    return mergeBucketPage(bucket, [session], bucket.total, bucket.page)
  }
  const items = [...bucket.items]
  const firstUnpinned = items.findIndex((item) => !item.is_pinned)
  items.splice(firstUnpinned < 0 ? items.length : firstUnpinned, 0, session)
  return {
    ...bucket,
    items,
    total: bucket.total + 1,
    loaded: true,
  }
}

/** 按实际移除的已加载行修正计数，批删时每个分组只遍历一次。 */
export function removeSessionsFromBuckets(
  buckets: Record<string, SidebarSessionBucket>,
  ids: ReadonlySet<string>,
): Record<string, SidebarSessionBucket> {
  const next = { ...buckets }
  for (const [key, bucket] of Object.entries(buckets)) {
    const items = bucket.items.filter((s) => !ids.has(s.id))
    const removed = bucket.items.length - items.length
    if (!removed) continue
    next[key] = {
      ...bucket,
      items,
      total: Math.max(0, bucket.total - removed),
    }
  }
  return next
}
