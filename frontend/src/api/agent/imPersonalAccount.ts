import { del, get, post } from '@/utils/request'

const path = (channelId: string) => `/api/v1/im-channels/${encodeURIComponent(channelId)}/personal-account`

export interface IMPairingCode {
  code: string
  expires_at: string
}

export async function getIMPersonalAccount(channelId: string, signal: AbortSignal): Promise<boolean> {
  const response = await get<{ data: { linked: boolean } }>(path(channelId), { signal })
  return response.data.linked
}

export async function issueIMPairingCode(channelId: string, signal: AbortSignal): Promise<IMPairingCode> {
  const response = await post<{ data: IMPairingCode }>(`${path(channelId)}/pairing-code`, {}, { signal })
  return response.data
}

export async function unlinkIMPersonalAccount(channelId: string, signal: AbortSignal): Promise<void> {
  await del(path(channelId), undefined, { signal })
}
