const { getSettings, normalizeBaseUrl } = require("./config");
const { t } = require("./i18n");

const HTTPS_BASE_URL = /^https:\/\/[^/?#@\s\\]+(?:\/[^?#\s\\]*)?$/i;

// 网页账号请求只带 Bearer；账号专用接口不得回退到租户 API Key。
function request(path, options = {}, settings = getSettings()) {
  const { baseUrl, accessToken, apiKey } = settings;
  if (!baseUrl) {
    return Promise.reject(new Error(t("missingBaseUrl")));
  }
  if ((accessToken || options.anonymous) && !HTTPS_BASE_URL.test(baseUrl)) {
    return Promise.reject(new Error(t("httpsRequired")));
  }
  if (options.accountOnly && !accessToken) {
    return Promise.reject(new Error(t("accountRequired")));
  }
  if (!options.anonymous && !accessToken && !apiKey) {
    return Promise.reject(new Error(t("missingApiKey")));
  }

  const header = {
    "Content-Type": "application/json",
    "X-Request-ID": `mp-${Date.now()}-${Math.random().toString(16).slice(2)}`
  };
  if (!options.anonymous) {
    if (accessToken) header.Authorization = `Bearer ${accessToken}`;
    else header["X-API-Key"] = apiKey;
  }

  return new Promise((resolve, reject) => {
    wx.request({
      url: `${baseUrl}${path}`,
      method: options.method || "GET",
      data: options.data,
      header,
      success(response) {
        if (response.statusCode >= 200 && response.statusCode < 300) {
          resolve(response.data);
          return;
        }
        const data = response.data || {};
        const serverError = typeof data.error === "string" ? data.error : data.error && data.error.message;
        const message = accessToken && response.statusCode === 401
          ? t("signInAgain")
          : serverError || data.message || `HTTP ${response.statusCode}`;
        reject(new Error(message));
      },
      fail(error) {
        reject(new Error(error.errMsg || "Network request failed."));
      }
    });
  });
}

async function login(baseUrl, email, password) {
  const response = await request("/api/v1/auth/login", {
    anonymous: true,
    method: "POST",
    data: { email, password }
  }, { baseUrl: normalizeBaseUrl(baseUrl) });
  if (!response || !response.success || typeof response.token !== "string" || !response.token) {
    throw new Error((response && response.message) || t("loginFailed"));
  }
  return response.token;
}

function listKnowledgeBases(settings) {
  return request("/api/v1/knowledge-bases", {}, settings);
}

function createKnowledgeFromURL(knowledgeBaseId, url, enableMultimodel = false, settings) {
  return request(`/api/v1/knowledge-bases/${encodeURIComponent(knowledgeBaseId)}/knowledge/url`, {
    method: "POST",
    data: {
      url,
      enable_multimodel: enableMultimodel
    }
  }, settings);
}

function createSession(knowledgeBaseId, settings) {
  return request("/api/v1/sessions", {
    method: "POST",
    data: knowledgeBaseId ? { knowledge_base_id: knowledgeBaseId } : {}
  }, settings);
}

function listDevices(settings) {
  return request("/api/v1/devices", { accountOnly: true }, settings);
}

function listSessions(page, pageSize, settings) {
  return request(`/api/v1/sessions?page=${page}&page_size=${pageSize}`, { accountOnly: true }, settings);
}

function loadMessages(sessionId, limit, beforeTime, settings) {
  const before = beforeTime ? `&before_time=${encodeURIComponent(beforeTime)}` : "";
  return request(`/api/v1/messages/${encodeURIComponent(sessionId)}/load?limit=${limit}${before}`, {
    accountOnly: true
  }, settings);
}

// 每条消息独立指定模式和设备，不能沿用服务端会话中的执行设置。
function knowledgeChat(sessionId, query, knowledgeBaseId, execution = {}, settings = getSettings()) {
  const { target = "ordinary", deviceId } = execution;
  if ((target === "ordinary" && deviceId) ||
      (target !== "ordinary" && ((target !== "local" && target !== "cloud") || !deviceId))) {
    return Promise.reject(new Error(t("invalidExecution")));
  }
  if (target !== "ordinary" && !settings.accessToken) {
    return Promise.reject(new Error(t("accountRequired")));
  }

  const data = { query };
  if (knowledgeBaseId) {
    data.knowledge_base_ids = [knowledgeBaseId];
  }
  if (settings.accessToken) data.execution_target = target;
  if (deviceId) data.execution_device_id = deviceId;

  return request(`/api/v1/knowledge-chat/${encodeURIComponent(sessionId)}`, {
    method: "POST",
    data
  }, settings);
}

module.exports = {
  createKnowledgeFromURL,
  createSession,
  knowledgeChat,
  listDevices,
  listKnowledgeBases,
  listSessions,
  loadMessages,
  login,
  request
};
