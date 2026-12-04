import { del, post } from '@/utils/request'

const base = '/api/v1/todos/feishu'

export interface FeishuPairingCode {
  code: string
  expires_at: string
}

export async function issueFeishuPairingCode(signal: AbortSignal): Promise<FeishuPairingCode> {
  const response = await post<{ data: FeishuPairingCode }>(`${base}/pairing-code`, {}, { signal })
  return response.data
}

export async function revokeFeishuLinks(): Promise<void> {
  await del(`${base}/links`)
}
