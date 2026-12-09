const { getSettings, sameConnection } = require("../../utils/config");
const { createSession, knowledgeChat, listDevices, listSessions, loadMessages } = require("../../utils/request");
const { readChatStream } = require("../../utils/sse");
const { applyNavTitle, applyTabBar, getMessages, t } = require("../../utils/i18n");

const SESSION_PAGE_SIZE = 30;
const MESSAGE_PAGE_SIZE = 30;

function buildViewModel() {
  const messages = getMessages();
  return {
    texts: messages,
    chatTitle: messages.chatTitle,
    chatSubtitle: messages.chatSubtitle,
    questionLabel: messages.question,
    questionPlaceholder: messages.questionPlaceholder,
    askText: messages.askWeKnora,
    answerLabel: messages.answer
  };
}

function responseItems(response) {
  return response && Array.isArray(response.data) ? response.data.filter(Boolean) : [];
}

Page({
  data: {
    texts: {},
    chatTitle: "知识问答",
    chatSubtitle: "向当前选中的 WeKnora 知识库提问。",
    questionLabel: "问题",
    questionPlaceholder: "输入你的问题…",
    askText: "向 WeKnora 提问",
    answerLabel: "回答",
    displayAnswer: "",
    loading: false,
    query: "",
    sessionId: "",
    accountMode: false,
    syncing: false,
    syncError: "",
    sessions: [],
    sessionOptions: [],
    sessionIndex: 0,
    sessionPage: 0,
    hasMoreSessions: false,
    history: [],
    olderBefore: "",
    devices: [],
    deviceOptions: [],
    deviceIndex: 0,
    execution: null,
    deviceReady: true
  },

  applyI18n() {
    this.setData(buildViewModel());
  },

  onLoad() {
    this.applyI18n();
  },

  onShow() {
    try {
      applyTabBar();
      applyNavTitle("navChat");
      this.applyI18n();
    } catch (error) {
      // keep fallback Chinese copy
    }

    const settings = getSettings();
    if (!sameConnection(this.connection, settings)) {
      this.connection = settings;
      this.setData({
        accountMode: Boolean(settings.accessToken), loading: false, syncing: false, syncError: "",
        sessionId: "", sessionIndex: 0, sessionPage: 0, sessions: [], hasMoreSessions: false,
        history: [], olderBefore: "", devices: [], deviceIndex: 0, execution: null, deviceReady: true,
        sessionOptions: [t("newSession")], deviceOptions: [t("ordinary")],
        displayAnswer: "", query: ""
      });
    }
    if (settings.accessToken) return this.refreshChat();
  },

  isCurrent(connection) {
    return this.connection === connection && sameConnection(connection, getSettings());
  },

  async sync(work) {
    if (!this.data.accountMode || this.data.loading || this.data.syncing) return;

    const connection = this.connection;
    if (!this.isCurrent(connection)) return;
    this.setData({ syncing: true, syncError: "" });
    try {
      await work(connection);
    } catch (error) {
      if (this.isCurrent(connection)) this.setData({ syncError: error.message });
    } finally {
      if (this.isCurrent(connection)) this.setData({ syncing: false });
    }
  },

  refreshChat() {
    return this.sync(async (connection) => {
      // 设备接口不可用时，仍可读取同一账号的会话与记录。
      const results = await Promise.allSettled([
        this.fetchDevices(connection),
        this.fetchSessions(connection, 1),
        this.data.sessionId && this.fetchHistory(connection, this.data.sessionId)
      ]);
      const failed = results.find((result) => result.status === "rejected");
      if (failed) throw failed.reason;
    });
  },

  async fetchDevices(connection) {
    this.setData({ devices: [], deviceOptions: [t("ordinary")], deviceIndex: 0, deviceReady: !this.data.execution });
    const response = await listDevices(connection);
    if (!this.isCurrent(connection)) return;

    const devices = responseItems(response)
      .filter((device) => device.id && (device.execution_kind === "local" || device.execution_kind === "cloud"))
      .map(({ id, name, execution_kind: target, execution_online }) => {
        const online = execution_online === true;
        const label = name ? `${name} (${id.slice(-8)})` : id;
        return { id, target, online, label: `${t(target)}: ${label}${online ? "" : ` (${t("offline")})`}` };
      });
    const { execution } = this.data;
    const index = execution ? devices.findIndex((device) => device.id === execution.id && device.target === execution.target) : -1;
    this.setData({
      devices, deviceOptions: [t("ordinary"), ...devices.map((device) => device.label)],
      deviceIndex: index + 1, deviceReady: !execution || (index >= 0 && devices[index].online)
    });
  },

  async fetchSessions(connection, page) {
    const response = await listSessions(page, SESSION_PAGE_SIZE, connection);
    if (!this.isCurrent(connection)) return;

    const items = responseItems(response);
    const sessions = page === 1 ? [] : this.data.sessions.slice();
    items.forEach((session) => {
      if (session.id && !sessions.some((item) => item.id === session.id)) {
        sessions.push({ id: session.id, label: session.title || `${t("untitledSession")} (${session.id})` });
      }
    });
    this.setData({
      sessions, sessionOptions: [t("newSession"), ...sessions.map((session) => session.label)],
      sessionPage: page, hasMoreSessions: page * (response.page_size || SESSION_PAGE_SIZE) < response.total,
      sessionIndex: sessions.findIndex((session) => session.id === this.data.sessionId) + 1
    });
  },

  loadMoreSessions() {
    return this.sync((connection) => this.fetchSessions(connection, this.data.sessionPage + 1));
  },

  onSessionChange(event) {
    const index = Number(event.detail.value);
    return this.sync(async (connection) => {
      if (index === 0) {
        this.newSession();
        return;
      }
      const session = this.data.sessions[index - 1];
      if (session) await this.fetchHistory(connection, session.id);
    });
  },

  newSession() {
    this.setData({ sessionId: "", sessionIndex: 0, history: [], olderBefore: "", displayAnswer: "" });
  },

  async fetchHistory(connection, sessionId, beforeTime = "") {
    const response = await loadMessages(sessionId, MESSAGE_PAGE_SIZE, beforeTime, connection);
    if (!this.isCurrent(connection)) return;

    const items = responseItems(response);
    const visible = items.filter((item) => (item.role === "user" || item.role === "assistant") && item.content)
      .map(({ id, role, content }) => ({ id, role, content }));
    this.setData({
      sessionId,
      sessionIndex: this.data.sessions.findIndex((session) => session.id === sessionId) + 1,
      displayAnswer: "",
      history: beforeTime ? visible.concat(this.data.history) : visible,
      olderBefore: items.length === MESSAGE_PAGE_SIZE ? (items[0].created_at || "") : ""
    });
  },

  loadOlderMessages() {
    const { sessionId, olderBefore } = this.data;
    return this.sync((connection) => this.fetchHistory(connection, sessionId, olderBefore));
  },

  onDeviceChange(event) {
    if (!this.data.accountMode || this.data.loading || this.data.syncing) return;
    const index = Number(event.detail.value);
    const device = this.data.devices[index - 1];
    if (index === 0 || device) {
      this.setData({ deviceIndex: index, execution: device || null, deviceReady: !device || device.online });
    }
  },

  clearDevice() {
    if (!this.data.loading && !this.data.syncing) {
      this.setData({ deviceIndex: 0, execution: null, deviceReady: true });
    }
  },

  onQueryInput(event) {
    this.setData({ query: event.detail.value });
  },

  async ask() {
    const { query, execution, loading, syncing, deviceReady } = this.data;
    if (loading || syncing || !query.trim()) return;

    const connection = this.connection;
    if (!this.isCurrent(connection)) return;
    const settings = getSettings();
    // 在创建会话前固定本次发送的身份、会话和设备，不按设备列表位置重新取值。
    const target = settings.accessToken && execution ? { target: execution.target, deviceId: execution.id } : {};
    let sessionId = this.data.sessionId;
    let sent = false;
    this.setData({ displayAnswer: "", loading: true, syncError: "" });
    try {
      if (target.deviceId && !deviceReady) throw new Error(t("unavailableDevice"));
      if (!sessionId) {
        const created = await createSession(settings.selectedKnowledgeBaseId, settings);
        if (!this.isCurrent(connection)) return;
        sessionId = created && created.data && created.data.id;
        if (!sessionId) throw new Error(t("sessionIdMissing"));
        this.setData({ sessionId });
      }

      sent = true;
      const response = await knowledgeChat(sessionId, query.trim(), settings.selectedKnowledgeBaseId, target, settings);
      if (!this.isCurrent(connection)) return;

      const rawResponse = typeof response === "string" ? response : JSON.stringify(response);
      const { answer, error } = readChatStream(rawResponse);
      if (error) throw new Error(error);
      if (settings.accessToken && !answer) throw new Error(t("noReply"));
      this.setData({ displayAnswer: answer || rawResponse, ...(settings.accessToken ? { query: "" } : {}) });
    } catch (error) {
      if (this.isCurrent(connection)) {
        wx.showModal({ title: t("chatFailed"), content: error.message, showCancel: false });
      }
    } finally {
      if (sent && settings.accessToken && this.isCurrent(connection)) {
        try {
          await this.fetchHistory(connection, sessionId);
        } catch (error) {
          if (this.isCurrent(connection)) this.setData({ syncError: error.message });
        }
      }
      if (this.isCurrent(connection)) this.setData({ loading: false });
    }
  }
});
