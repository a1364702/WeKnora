const assert = require("node:assert/strict");
const test = require("node:test");
const { login, listDevices, listSessions, loadMessages, knowledgeChat } = require("../utils/request");
const { getSettings, saveSettings } = require("../utils/config");

const baseUrl = "https://weknora.example.com";
const webSettings = { baseUrl, apiKey: "tenant-key", accessToken: "web-token", locale: "en" };

function mockWx(initial, respond) {
  let stored = { ...initial };
  const requests = [];
  const errors = [];
  global.wx = {
    getStorageSync: () => stored,
    setStorageSync: (key, value) => { stored = value; },
    request(options) {
      const path = options.url.replace(baseUrl, "");
      requests.push({ path, method: options.method, header: options.header, data: options.data });
      options.success(respond(path, options));
    },
    setTabBarItem() {},
    setNavigationBarTitle() {},
    showModal: ({ content }) => errors.push(content)
  };
  return { requests, errors };
}

function loadChatPage() {
  global.Page = (definition) => {
    page = { ...definition, setData(patch) { Object.assign(this.data, patch); } };
  };
  let page;
  delete require.cache[require.resolve("../pages/chat/chat")];
  require("../pages/chat/chat");
  return page;
}

test("web sign-in uses the HTTPS auth endpoint without either stored credential", async () => {
  const { requests } = mockWx(webSettings, () => ({ statusCode: 200, data: { success: true, token: "fresh-token" } }));
  await assert.rejects(login("http://weknora.example.com", "me@example.com", "password"), /HTTPS/);
  assert.equal(await login(`${baseUrl}/`, "me@example.com", "password"), "fresh-token");
  assert.equal(requests.length, 1);
  const [request] = requests;
  assert.equal(request.path, "/api/v1/auth/login");
  assert.equal(request.method, "POST");
  assert.deepEqual(request.data, { email: "me@example.com", password: "password" });
  assert.equal(request.header.Authorization, undefined);
  assert.equal(request.header["X-API-Key"], undefined);
});

test("account knowledge chat always carries the per-message mode and exact optional device", async () => {
  const { requests } = mockWx(webSettings, () => ({ statusCode: 200 }));
  await knowledgeChat("shared", "hello", "kb");
  await knowledgeChat("shared", "hello", "kb", { target: "local", deviceId: "chosen-pc" });
  await knowledgeChat("shared", "hello", "kb", { target: "cloud", deviceId: "chosen-vm" });
  await assert.rejects(knowledgeChat("shared", "hello", "kb", { target: "cloud" }), /valid execution/);
  assert.deepEqual(requests.map(({ data }) => data), [
    { query: "hello", knowledge_base_ids: ["kb"], execution_target: "ordinary" },
    { query: "hello", knowledge_base_ids: ["kb"], execution_target: "local", execution_device_id: "chosen-pc" },
    { query: "hello", knowledge_base_ids: ["kb"], execution_target: "cloud", execution_device_id: "chosen-vm" }
  ]);
  for (const request of requests) {
    assert.equal(request.path, "/api/v1/knowledge-chat/shared");
    assert.equal(request.header.Authorization, "Bearer web-token");
    assert.equal(request.header["X-API-Key"], undefined);
  }
});

test("tenant keys cannot use account-only routes and an expired bearer never retries with the key", async () => {
  const legacy = mockWx({ ...webSettings, accessToken: "" }, () => ({ statusCode: 200 }));
  await assert.rejects(listDevices(), /Sign in/);
  await assert.rejects(listSessions(1, 30), /Sign in/);
  await assert.rejects(loadMessages("shared", 30), /Sign in/);
  await assert.rejects(knowledgeChat("shared", "hello", "", { target: "cloud", deviceId: "vm" }), /Sign in/);
  await knowledgeChat("ordinary", "hello");
  assert.equal(legacy.requests.length, 1);
  assert.deepEqual(legacy.requests[0].data, { query: "hello" });
  assert.equal(legacy.requests[0].header["X-API-Key"], "tenant-key");
  assert.equal(legacy.requests[0].header.Authorization, undefined);

  const account = mockWx(webSettings, () => ({ statusCode: 401 }));
  await assert.rejects(listDevices(), /expired/);
  assert.equal(account.requests.length, 1);
  assert.equal(account.requests[0].header["X-API-Key"], undefined);
});

test("changing servers clears saved credentials and knowledge selection", () => {
  mockWx({ ...webSettings, selectedKnowledgeBaseId: "kb" });
  saveSettings({ baseUrl: "https://other.example.com" });
  assert.deepEqual(getSettings(), {
    baseUrl: "https://other.example.com", apiKey: "", accessToken: "", selectedKnowledgeBaseId: "", locale: "en"
  });
});

test("chat resumes a shared conversation and never substitutes another device", async () => {
  const messages = [
    { id: "q", role: "user", content: "Asked on the web" },
    { id: "a", role: "assistant", content: "Answered on desktop" }
  ];
  const chosen = { id: "pc-1", name: "Desktop", execution_kind: "local", execution_online: true };
  const other = { id: "pc-2", name: "Desktop", execution_kind: "local", execution_online: true };
  let devices = [chosen, other];
  const sessions = [{ id: "shared", title: "From the web" }];
  const { requests, errors } = mockWx(webSettings, (path) => {
    if (path === "/api/v1/devices") return { statusCode: 200, data: { data: devices } };
    if (path === "/api/v1/sessions?page=1&page_size=30") {
      return { statusCode: 200, data: { data: sessions, total: sessions.length } };
    }
    if (path === "/api/v1/messages/shared/load?limit=30") return { statusCode: 200, data: { data: messages } };
    assert.equal(path, "/api/v1/knowledge-chat/shared");
    return { statusCode: 200, data: 'event: message\r\ndata: {"response_type":"error","content":"Selected device is offline"}\r\n\r\n' };
  });
  const page = loadChatPage();
  await page.onShow();
  await page.onSessionChange({ detail: { value: "1" } });
  assert.deepEqual(page.data.history, messages);

  page.onDeviceChange({ detail: { value: "1" } });
  devices = [other, chosen];
  sessions.unshift({ id: "new", title: "Newer conversation" });
  await page.refreshChat();
  assert.equal(page.data.deviceIndex, 2);
  assert.equal(page.data.sessionIndex, 2);
  page.onQueryInput({ detail: { value: "run here" } });
  await page.ask();
  assert.deepEqual(errors, ["Selected device is offline"]);

  devices = [other, { ...chosen, online: true, execution_online: false }];
  await page.refreshChat();
  assert.equal(page.data.deviceReady, false);
  await page.ask();
  devices = [other];
  await page.refreshChat();
  assert.equal(page.data.execution.id, "pc-1");
  assert.equal(page.data.deviceReady, false);
  await page.ask();

  assert.equal(requests.filter(({ method }) => method === "POST").length, 1);
  assert.deepEqual(requests.find(({ method }) => method === "POST").data, {
    query: "run here", execution_target: "local", execution_device_id: "pc-1"
  });
});
