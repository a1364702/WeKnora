package workspaceturn

// Job 是设备执行一次对话所需的消息，不携带模型凭据或本地目录。
type Job struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id"`
	ProjectID string    `json:"project_id,omitempty"`
	Query     string    `json:"query"`
	History   []Message `json:"history,omitempty"`
}

// Message 是设备可用于构造模型上下文的一条对话消息。
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Update 是可同步的执行事件；工具事件不携带参数或文件正文。
type Update struct {
	Sequence int    `json:"sequence"`
	Kind     string `json:"kind"`
	Tool     string `json:"tool,omitempty"`
	CallID   string `json:"call_id,omitempty"`
	Content  string `json:"content,omitempty"`
}

const (
	KindToolCall   = "tool_call"
	KindToolResult = "tool_result"
	KindToolError  = "tool_error"
	KindAnswer     = "answer"
	KindFailed     = "failed"
)
