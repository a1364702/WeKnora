import { get, post, put, patch, del, postChat, getDown, postUpload } from "../../utils/request";
import type { ProjectRequestScope } from '@/api/projects';

export type SessionKind = '' | 'assistant';
export type SessionExecutionTarget = 'ordinary' | 'local' | 'cloud';

/** 本轮消息的执行位置；设备模式必须指定目标设备。 */
export type ChatExecution =
  | { execution_target: 'ordinary'; execution_device_id?: never }
  | { execution_target: 'local' | 'cloud'; execution_device_id: string };

export interface SessionSummary {
  id: string;
  kind: SessionKind;
  title: string;
  created_at: string;
  updated_at: string;
  project_id?: string | null;
  execution_target?: SessionExecutionTarget;
}

export interface CreateSessionRequest {
  title?: string;
  description?: string;
  project_dir?: string;
  project_id?: string;
  kind?: SessionKind;
  /** 保存输入区的执行目标偏好，不授予对应的执行权限。 */
  execution_target?: SessionExecutionTarget;
  /** 设备模式的目标设备 ID；桌面端的本地模式提交当前电脑的 ID。 */
  execution_device_id?: string;
}

export async function createSessions(data: CreateSessionRequest = {}, scope?: ProjectRequestScope) {
  return post("/api/v1/sessions", data, scope);
}

export interface VoiceTranscription {
  text: string;
  duration?: number;
}

// Transcribes a dictated clip with the agent's ASR model. The agent must have
// audio upload enabled and an ASR model selected.
export async function transcribeVoice(
  audio: Blob,
  agentId: string,
  agentSourceTenantId?: string,
  locale?: string,
): Promise<{ success: boolean; data: VoiceTranscription }> {
  const form = new FormData();
  form.append("file", audio, "voice.wav");
  form.append("agent_id", agentId);
  if (agentSourceTenantId) form.append("agent_source_tenant_id", agentSourceTenantId);
  // The backend turns the UI locale into the ASR language hint (zh-CN -> zh).
  if (locale) form.append("locale", locale);
  // Upstream ASR services can take a while on long clips.
  return postUpload("/api/v1/sessions/transcriptions", form, undefined, { timeout: 120000 });
}

export async function getSessionsList(page: number, page_size: number, source?: string, kind?: SessionKind, projectId?: string, scope?: ProjectRequestScope, unassignedOnly = false, archived = false) {
  const params = new URLSearchParams({ page: String(page), page_size: String(page_size) });
  if (source) {
    params.set("source", source);
  }
  if (kind) params.set("kind", kind);
  if (projectId) params.set("project_id", projectId);
  if (unassignedOnly) params.set("unassigned", "true");
  if (archived) params.set("archived", "true");
  return get(`/api/v1/sessions?${params.toString()}`, scope);
}

export async function pinSession(session_id: string) {
  return post(`/api/v1/sessions/${session_id}/pin`, {});
}

export async function unpinSession(session_id: string) {
  return del(`/api/v1/sessions/${session_id}/pin`);
}

export async function generateSessionsTitle(session_id: string, data: any) {
  return post(`/api/v1/sessions/${session_id}/generate_title`, data);
}

export async function updateSession(session_id: string, data: { title: string; description?: string }) {
  return put(`/api/v1/sessions/${session_id}`, data);
}

export function restoreArchivedSession(sessionId: string, scope: ProjectRequestScope) {
  return patch(`/api/v1/sessions/${encodeURIComponent(sessionId)}/archive`, { archived: false }, scope);
}

/** 仅保存输入区偏好；不会修改标题、移动项目或授权设备。 */
export function updateSessionExecution(
  sessionId: string,
  target: SessionExecutionTarget,
  deviceId: string,
  scope: ProjectRequestScope,
) {
  return patch(`/api/v1/sessions/${sessionId}/execution-target`, {
    execution_target: target,
    execution_device_id: deviceId,
  }, scope);
}

export async function forkSession(
  session_id: string,
  data: { message_id: string; title?: string },
) {
  return post(`/api/v1/sessions/${session_id}/fork`, data, { timeout: 180000 });
}

export async function rewindSession(
  session_id: string,
  data: { message_id: string },
) {
  return post(`/api/v1/sessions/${session_id}/rewind`, data, { timeout: 180000 });
}

export async function knowledgeChat(data: { session_id: string; query: string; }) {
  return postChat(`/api/v1/knowledge-chat/${data.session_id}`, { query: data.query, channel: "web" });
}

// Agent chat with streaming support
export async function agentChat(data: { 
  session_id: string; 
  query: string;
  knowledge_base_ids?: string[];
  agent_enabled: boolean;
}) {
  return postChat(`/api/v1/agent-chat/${data.session_id}`, { 
    query: data.query,
    knowledge_base_ids: data.knowledge_base_ids,
    agent_enabled: data.agent_enabled,
    channel: "web"
  });
}

export async function getMessageList(data: { session_id: string; limit: number, created_at: string }) {
  if (data.created_at) {
    return get(`/api/v1/messages/${data.session_id}/load?before_time=${encodeURIComponent(data.created_at)}&limit=${data.limit}`);
  } else {
    return get(`/api/v1/messages/${data.session_id}/load?limit=${data.limit}`);
  }
}

export async function delSession(session_id: string) {
  return del(`/api/v1/sessions/${session_id}`);
}

export async function batchDelSessions(ids: string[]) {
  return del(`/api/v1/sessions/batch`, { ids });
}

export async function deleteAllSessions() {
  return del(`/api/v1/sessions/batch`, { delete_all: true });
}

/** 会话页面可传入预期账号和空间，避免切换后仍使用旧会话的详情请求。 */
export async function getSession(session_id: string, scope?: ProjectRequestScope) {
  return get(`/api/v1/sessions/${session_id}`, scope);
}

export async function stopSession(session_id: string, message_id: string) {
  return post(`/api/v1/sessions/${session_id}/stop`, { message_id });
}

export async function clearSessionMessages(session_id: string) {
  return del(`/api/v1/sessions/${session_id}/messages`);
}

// ---------------------------------------------------------------------------
// Skill artifacts (files generated by skill scripts during agent turns)
//
// The backend keeps the physical storage path private and indexes each file by
// its position (:index) in the owning assistant message. The list endpoints
// return metadata only — clients must go through downloadArtifact to fetch
// the actual bytes so ownership checks always run server-side.
// ---------------------------------------------------------------------------

export interface ArtifactMeta {
  index: number;
  /**
   * `resource://<handle>` — the artifact's stable identity, and the destination
   * the answer body references. Empty when the deployment runs without a
   * resource catalog, in which case the body references files by name.
   */
  handle?: string;
  file_name: string;
  file_type: string;
  file_size: number;
  source_path: string;
  mod_time: string;
  created_at: string;
  /**
   * Set when the user deleted the file. The entry stays in the list so the
   * artifacts after it keep their index — which is their download address —
   * so clients filter on this rather than on position.
   */
  deleted_at?: string;
}

// listMessageArtifacts returns the artifacts attached to a single assistant
// message. Used by the drawer opened from the message action toolbar.
export async function listMessageArtifacts(session_id: string, message_id: string) {
  return get(
    `/api/v1/sessions/${session_id}/messages/${message_id}/artifacts`,
  );
}

// listSessionArtifacts returns every artifact recorded against the whole
// session, in creation order. Powers "download everything generated in this
// chat" drawers.
export async function listSessionArtifacts(session_id: string) {
  return get(`/api/v1/sessions/${session_id}/artifacts`);
}

// downloadArtifact streams a single artifact's bytes as a Blob so the caller
// can trigger a browser download. A plain `<a href>` cannot be used because
// axios attaches the Bearer token per request; issuing the download via
// `getDown` keeps auth intact and lets the response be turned into an
// object URL.
export async function downloadArtifact(
  session_id: string,
  message_id: string,
  index: number,
): Promise<Blob> {
  return getDown(
    `/api/v1/sessions/${session_id}/messages/${message_id}/artifacts/${index}/download`,
  );
}

// deleteMessageArtifact removes a generated file from the session. The stored
// bytes are reclaimed, so this is not reversible; callers confirm first.
//
// The in-chat panel lists every regeneration of a file as its own row, so it
// deletes exactly the row the user clicked. The artifact library folds them
// into one entry and passes all_versions.
export async function deleteMessageArtifact(
  session_id: string,
  message_id: string,
  index: number,
  allVersions = false,
) {
  const query = allVersions ? '?all_versions=true' : '';
  return del(
    `/api/v1/sessions/${session_id}/messages/${message_id}/artifacts/${index}${query}`,
  );
}

export async function getHostApprovalMode(session_id: string) {
  return get(`/api/v1/sessions/${encodeURIComponent(session_id)}/host-approval-mode`);
}

export async function setHostApprovalMode(session_id: string, mode: 'ask' | 'auto') {
  return put(`/api/v1/sessions/${encodeURIComponent(session_id)}/host-approval-mode`, { mode });
}
