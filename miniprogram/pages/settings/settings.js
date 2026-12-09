const { getSettings, normalizeBaseUrl, saveSettings } = require("../../utils/config");
const { applyNavTitle, applyTabBar, getLocale, getMessages, setLocale, t } = require("../../utils/i18n");
const { login } = require("../../utils/request");

const LANGUAGE_VALUES = ["zh", "en"];

function buildViewModel(locale, languageIndex) {
  const messages = getMessages(locale);
  const languageLabels = [messages.languageZh, messages.languageEn];
  return {
    texts: messages,
    settingsTitle: messages.settingsTitle,
    settingsSubtitle: messages.settingsSubtitle,
    apiBaseUrlLabel: messages.apiBaseUrl,
    apiBaseUrlPlaceholder: messages.apiBaseUrlPlaceholder,
    apiKeyLabel: messages.apiKey,
    apiKeyPlaceholder: messages.apiKeyPlaceholder,
    languageLabel: messages.language,
    saveSettingsText: messages.saveSettings,
    languageLabels,
    displayLanguageLabel: languageLabels[languageIndex] || languageLabels[0]
  };
}

Page({
  data: {
    texts: {},
    settingsTitle: "连接 WeKnora",
    settingsSubtitle: "使用租户 API Key，或登录 WeKnora 账号。",
    apiBaseUrlLabel: "API 地址",
    apiBaseUrlPlaceholder: "https://your-weknora.example.com",
    apiKeyLabel: "API Key",
    apiKeyPlaceholder: "sk-...",
    languageLabel: "界面语言",
    saveSettingsText: "保存设置",
    displayLanguageLabel: "中文",
    baseUrl: "",
    apiKey: "",
    email: "",
    password: "",
    signedIn: false,
    signingIn: false,
    languageIndex: 0,
    languageLabels: ["中文", "English"]
  },

  refreshI18n() {
    const locale = getLocale();
    let languageIndex = LANGUAGE_VALUES.indexOf(locale);
    if (languageIndex < 0) {
      languageIndex = 0;
    }
    this.setData({ ...buildViewModel(locale, languageIndex), languageIndex });
    applyTabBar(locale);
    applyNavTitle("navSettings", locale);
  },

  onLoad() {
    this.refreshI18n();
  },

  onShow() {
    try {
      const settings = getSettings();
      this.setData({
        baseUrl: settings.baseUrl,
        apiKey: settings.apiKey,
        signedIn: Boolean(settings.accessToken)
      });
      this.refreshI18n();
    } catch (error) {
      // keep fallback Chinese copy
    }
  },

  onBaseUrlInput(event) {
    this.setData({ baseUrl: event.detail.value });
  },

  onApiKeyInput(event) {
    this.setData({ apiKey: event.detail.value });
  },

  onEmailInput(event) {
    this.setData({ email: event.detail.value });
  },

  onPasswordInput(event) {
    this.setData({ password: event.detail.value });
  },

  async signIn() {
    const { baseUrl, email, password, signingIn } = this.data;
    if (signingIn || !email.trim() || !password) return;

    this.setData({ signingIn: true, password: "" });
    try {
      const accessToken = await login(baseUrl, email.trim(), password);
      const settings = saveSettings({ baseUrl, accessToken });
      this.setData({ baseUrl: settings.baseUrl, apiKey: settings.apiKey, signedIn: true, email: "" });
    } catch (error) {
      wx.showModal({ title: t("loginFailed"), content: error.message, showCancel: false });
    } finally {
      this.setData({ signingIn: false });
    }
  },

  signOut() {
    saveSettings({ accessToken: "" });
    this.setData({ signedIn: false, email: "", password: "" });
  },

  onLanguageChange(event) {
    const languageIndex = Number(event.detail.value);
    const locale = LANGUAGE_VALUES[languageIndex] || "zh";
    setLocale(locale);
    this.setData({ languageIndex });
    this.refreshI18n();
  },

  save() {
    if (this.data.signingIn) return;

    const current = getSettings();
    const baseUrl = normalizeBaseUrl(this.data.baseUrl);
    const apiKey = baseUrl !== current.baseUrl && this.data.apiKey === current.apiKey ? "" : this.data.apiKey;
    const settings = saveSettings({
      baseUrl,
      apiKey,
      locale: LANGUAGE_VALUES[this.data.languageIndex] || getLocale()
    });
    this.setData({ baseUrl, apiKey, signedIn: Boolean(settings.accessToken) });
    this.refreshI18n();
    wx.showToast({ title: t("saved"), icon: "success" });
  }
});
