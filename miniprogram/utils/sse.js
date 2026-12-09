function parseSSE(raw) {
  if (!raw || typeof raw !== "string") {
    return [];
  }

  return raw
    .split(/\r?\n(?:\r?\n)+/)
    .map((block) => block.trim())
    .filter(Boolean)
    .map((block) => {
      const event = { event: "message", data: "" };
      block.split(/\n/).forEach((line) => {
        if (line.startsWith("event:")) {
          event.event = line.slice(6).trim();
        }
        if (line.startsWith("data:")) {
          event.data += line.slice(5).trim();
        }
      });
      return event;
    })
    .filter((event) => event.data);
}

function readChatStream(raw) {
  const result = { answer: "", error: "" };
  parseSSE(raw).forEach((event) => {
    let payload;
    try {
      payload = JSON.parse(event.data);
    } catch (error) {
      return;
    }
    if (!payload) return;
    if (payload.response_type === "answer" && typeof payload.content === "string") {
      result.answer += payload.content;
    }
    if (payload.response_type === "error" || event.event === "error") {
      result.error = payload.content || payload.message || "Chat request failed.";
    }
  });
  return result;
}

function collectAnswerFromSSE(raw) {
  return readChatStream(raw).answer;
}

module.exports = {
  collectAnswerFromSSE,
  parseSSE,
  readChatStream
};
