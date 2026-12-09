const STORAGE_KEY = "weknora_settings";

function normalizeBaseUrl(baseUrl) {
  if (!baseUrl || typeof baseUrl !== "string") {
    return "";
  }

  return baseUrl.trim().replace(/\/+$/, "");
}

function normalizeLocale(locale) {
  return locale === "en" ? "en" : "zh";
}

function getSettings() {
  const stored = wx.getStorageSync(STORAGE_KEY) || {};
  return {
    baseUrl: normalizeBaseUrl(stored.baseUrl || ""),
    apiKey: stored.apiKey || "",
    accessToken: stored.accessToken || "",
    selectedKnowledgeBaseId: stored.selectedKnowledgeBaseId || "",
    locale: normalizeLocale(stored.locale || "zh")
  };
}

function isConfigured(settings) {
  return Boolean(settings.baseUrl && (settings.accessToken || settings.apiKey));
}

// 会话和知识库选择只属于当前服务器和认证身份。
function sameConnection(left, right) {
  return Boolean(left && right && left.baseUrl === right.baseUrl &&
    left.accessToken === right.accessToken && (left.accessToken || left.apiKey === right.apiKey));
}

function saveSettings(settings) {
  const current = getSettings();
  const nextBaseUrl =
    settings.baseUrl !== undefined && settings.baseUrl !== null
      ? settings.baseUrl
      : current.baseUrl;
  const nextLocale =
    settings.locale !== undefined && settings.locale !== null
      ? settings.locale
      : current.locale;
  const next = {
    baseUrl: normalizeBaseUrl(nextBaseUrl),
    locale: normalizeLocale(nextLocale)
  };
  const sameServer = next.baseUrl === current.baseUrl;
  next.apiKey = settings.apiKey !== undefined ? settings.apiKey : (sameServer ? current.apiKey : "");
  next.accessToken = settings.accessToken !== undefined ? settings.accessToken : (sameServer ? current.accessToken : "");
  next.selectedKnowledgeBaseId = settings.selectedKnowledgeBaseId !== undefined
    ? settings.selectedKnowledgeBaseId
    : (sameConnection(current, next) ? current.selectedKnowledgeBaseId : "");
  wx.setStorageSync(STORAGE_KEY, next);
  return next;
}

module.exports = {
  STORAGE_KEY,
  getSettings,
  isConfigured,
  normalizeBaseUrl,
  normalizeLocale,
  sameConnection,
  saveSettings
};
