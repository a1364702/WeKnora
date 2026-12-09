const { getSettings, saveSettings } = require("./config");

const MESSAGES = {
  zh: {
    tabKnowledge: "知识库",
    tabChat: "问答",
    tabSettings: "设置",
    navKnowledge: "知识库",
    navChat: "问答",
    navSettings: "设置",
    knowledgeTitle: "WeKnora 知识库",
    knowledgeSubtitle: "在微信中选择知识库，导入网页或提问。",
    needsSettings: "请先配置 WeKnora API 地址，并登录账号或填写 API Key。",
    openSettings: "打开设置",
    knowledgeBase: "知识库",
    tapToSelect: "点击选择",
    refreshKnowledgeBases: "刷新知识库列表",
    urlLabel: "网页链接",
    urlPlaceholder: "https://github.com/Tencent/WeKnora",
    importUrl: "导入链接",
    loadedKnowledgeBases: "已加载 {count} 个知识库。",
    noKnowledgeBases: "未找到知识库。",
    loadFailed: "加载失败",
    imported: "导入成功",
    importFailed: "导入失败",
    chatTitle: "知识问答",
    chatSubtitle: "向当前选中的 WeKnora 知识库提问。",
    question: "问题",
    questionPlaceholder: "输入你的问题…",
    askWeKnora: "向 WeKnora 提问",
    answer: "回答",
    chatFailed: "问答失败",
    sessionIdMissing: "会话接口未返回 session id。",
    settingsTitle: "连接 WeKnora",
    settingsSubtitle: "使用租户 API Key，或登录 WeKnora 账号。",
    apiBaseUrl: "API 地址",
    apiBaseUrlPlaceholder: "https://your-weknora.example.com",
    apiKey: "API Key",
    apiKeyPlaceholder: "sk-...",
    language: "界面语言",
    languageZh: "中文",
    languageEn: "English",
    saveSettings: "保存设置",
    saved: "已保存",
    missingBaseUrl: "请先配置 WeKnora API 地址。",
    missingApiKey: "请先配置 WeKnora API Key。",
    accountMode: "账号跨设备模式",
    accountHint: "使用 HTTPS 地址和网页版账号登录，无需配对。登录后使用账号权限而非 API Key。",
    signedIn: "已登录 WeKnora 账号。",
    email: "邮箱",
    password: "密码",
    signIn: "登录",
    signOut: "退出小程序账号",
    loginFailed: "登录失败",
    httpsRequired: "账号模式需要 HTTPS API 地址。",
    signInAgain: "账号登录已失效，请在设置中退出并重新登录。",
    accountRequired: "此操作需要登录 WeKnora 账号。",
    invalidExecution: "请选择有效的执行模式和设备。",
    session: "会话",
    newSession: "新建会话",
    untitledSession: "未命名会话",
    moreSessions: "加载更多会话",
    refreshChat: "刷新会话记录和设备",
    olderMessages: "加载更早的消息",
    execution: "本条消息的执行位置",
    ordinary: "普通问答",
    local: "本机",
    cloud: "云端设备",
    offline: "离线",
    unavailableDevice: "所选设备不可用，消息未发送。请选择在线设备或切换到普通问答。",
    noReply: "未收到完整回答，可刷新会话查看结果。"
  },
  en: {
    tabKnowledge: "Knowledge",
    tabChat: "Chat",
    tabSettings: "Settings",
    navKnowledge: "Knowledge",
    navChat: "Chat",
    navSettings: "Settings",
    knowledgeTitle: "WeKnora Knowledge",
    knowledgeSubtitle: "Import a web page into a selected knowledge base from WeChat.",
    needsSettings: "Set the WeKnora API base URL and sign in or enter an API key.",
    openSettings: "Open Settings",
    knowledgeBase: "Knowledge Base",
    tapToSelect: "Tap to select",
    refreshKnowledgeBases: "Refresh knowledge bases",
    urlLabel: "URL",
    urlPlaceholder: "https://github.com/Tencent/WeKnora",
    importUrl: "Import URL",
    loadedKnowledgeBases: "Loaded {count} knowledge bases.",
    noKnowledgeBases: "No knowledge bases found.",
    loadFailed: "Load failed",
    imported: "Imported",
    importFailed: "Import failed",
    chatTitle: "Knowledge Chat",
    chatSubtitle: "Ask the selected WeKnora knowledge base.",
    question: "Question",
    questionPlaceholder: "Ask something...",
    askWeKnora: "Ask WeKnora",
    answer: "Answer",
    chatFailed: "Chat failed",
    sessionIdMissing: "The session API did not return a session id.",
    settingsTitle: "Connect WeKnora",
    settingsSubtitle: "Use a tenant API key or sign in to your WeKnora account.",
    apiBaseUrl: "API Base URL",
    apiBaseUrlPlaceholder: "https://your-weknora.example.com",
    apiKey: "API Key",
    apiKeyPlaceholder: "sk-...",
    language: "Language",
    languageZh: "中文",
    languageEn: "English",
    saveSettings: "Save settings",
    saved: "Saved",
    missingBaseUrl: "Please configure the WeKnora API base URL first.",
    missingApiKey: "Please configure the WeKnora API key first.",
    accountMode: "Cross-device account mode",
    accountHint: "Sign in with your web account over HTTPS. No pairing is needed. Requests use the account, not the API key.",
    signedIn: "Signed in to your WeKnora account.",
    email: "Email",
    password: "Password",
    signIn: "Sign in",
    signOut: "Sign out of this mini program",
    loginFailed: "Sign-in failed",
    httpsRequired: "Account mode requires an HTTPS API base URL.",
    signInAgain: "Your sign-in has expired. Sign out and back in from Settings.",
    accountRequired: "Sign in to your WeKnora account to do this.",
    invalidExecution: "Select a valid execution mode and device.",
    session: "Conversation",
    newSession: "New conversation",
    untitledSession: "Untitled conversation",
    moreSessions: "Load more conversations",
    refreshChat: "Refresh history and devices",
    olderMessages: "Load earlier messages",
    execution: "Run this message on",
    ordinary: "Ordinary chat",
    local: "Local",
    cloud: "Cloud device",
    offline: "offline",
    unavailableDevice: "The selected device is unavailable and the message was not sent. Select an online device or switch to ordinary chat.",
    noReply: "No complete reply was received. Refresh the conversation to check the result."
  }
};

function normalizeLocale(locale) {
  return locale === "en" ? "en" : "zh";
}

function getLocale() {
  return normalizeLocale(getSettings().locale);
}

function setLocale(locale) {
  const next = normalizeLocale(locale);
  saveSettings({ locale: next });
  return next;
}

function t(key, vars = {}, locale = getLocale()) {
  const table = MESSAGES[normalizeLocale(locale)] || MESSAGES.zh;
  let text = table[key] || MESSAGES.en[key] || key;
  Object.keys(vars).forEach((name) => {
    text = text.replace(new RegExp(`\\{${name}\\}`, "g"), String(vars[name]));
  });
  return text;
}

function getMessages(locale = getLocale()) {
  return MESSAGES[normalizeLocale(locale)] || MESSAGES.zh;
}

function applyTabBar(locale = getLocale()) {
  const lang = normalizeLocale(locale);
  const items = [
    {
      index: 0,
      text: t("tabKnowledge", {}, lang),
      iconPath: "assets/tab/knowledge.png",
      selectedIconPath: "assets/tab/knowledge-active.png"
    },
    {
      index: 1,
      text: t("tabChat", {}, lang),
      iconPath: "assets/tab/chat.png",
      selectedIconPath: "assets/tab/chat-active.png"
    },
    {
      index: 2,
      text: t("tabSettings", {}, lang),
      iconPath: "assets/tab/settings.png",
      selectedIconPath: "assets/tab/settings-active.png"
    }
  ];
  items.forEach((item) => {
    try {
      wx.setTabBarItem(item);
    } catch (error) {
      // ignore when called outside tab page context
    }
  });
}

function applyNavTitle(key, locale = getLocale()) {
  try {
    wx.setNavigationBarTitle({ title: t(key, {}, locale) });
  } catch (error) {
    // ignore in non-page contexts
  }
}

module.exports = {
  MESSAGES,
  applyNavTitle,
  applyTabBar,
  getLocale,
  getMessages,
  normalizeLocale,
  setLocale,
  t
};
