// 接口返回十进制字符串，实时事件使用 bigint，统一按整数比较，避免丢失精度。
export function resourceVersion(resource?: { version?: string | bigint }): bigint {
  return BigInt(resource?.version || 0n)
}

// 版本为 0 时每次都回查，正版本只处理比当前版本更新的通知。
export function isNewerVersion(incoming: bigint, current: bigint): boolean {
  return incoming === 0n || (incoming > 0n && incoming > current)
}
