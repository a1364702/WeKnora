package workspaceturn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	modelRequestTimeout   = 45 * time.Second
	maxModelResponseBytes = 2 << 20
)

// Model 在执行端完成一次模型调用；实现必须遵守 ctx 的取消和期限。
type Model interface {
	Complete(ctx context.Context, messages []ModelMessage, tools []ToolDefinition) (ModelMessage, error)
}

// ModelMessage 是发送给模型的本地上下文，不用于同步 Update。
type ModelMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type ToolCall struct {
	ID       string    `json:"id"`
	Type     string    `json:"type"`
	Function CallInput `json:"function"`
}

type CallInput struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ToolDefinition struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

type ToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// OpenAIConfig 只从运行设备取得，不属于同步协议。BaseURL 应包含服务要求的版本前缀（例如 /v1）。
type OpenAIConfig struct {
	BaseURL string
	APIKey  string
	Model   string
}

type OpenAIModel struct {
	endpoint string
	apiKey   string
	model    string
	client   *http.Client
}

// NewOpenAIModelFromEnv 从本机进程读取配置；未配置时不会改用云端 Agent 或默认供应方。
func NewOpenAIModelFromEnv() (*OpenAIModel, error) {
	return NewOpenAIModel(OpenAIConfig{
		BaseURL: os.Getenv("WEKNORA_WORKSPACE_MODEL_BASE_URL"),
		APIKey:  os.Getenv("WEKNORA_WORKSPACE_MODEL_API_KEY"),
		Model:   os.Getenv("WEKNORA_WORKSPACE_MODEL_NAME"),
	})
}

// NewOpenAIModel 创建非流式 Chat Completions 客户端，单次请求限时 45 秒、响应最多 2 MiB。
func NewOpenAIModel(config OpenAIConfig) (*OpenAIModel, error) {
	baseURL, err := url.Parse(strings.TrimSpace(config.BaseURL))
	if err != nil || baseURL.Hostname() == "" || (baseURL.Scheme != "http" && baseURL.Scheme != "https") ||
		baseURL.User != nil || baseURL.RawQuery != "" || baseURL.ForceQuery || baseURL.Fragment != "" {
		return nil, errors.New("workspace model requires an HTTP(S) base URL without credentials, query or fragment")
	}
	model := strings.TrimSpace(config.Model)
	if model == "" {
		return nil, errors.New("workspace model name is required")
	}
	baseURL.Path = strings.TrimRight(baseURL.Path, "/") + "/chat/completions"
	baseURL.RawPath = ""
	return &OpenAIModel{
		endpoint: baseURL.String(),
		apiKey:   strings.TrimSpace(config.APIKey),
		model:    model,
		client: &http.Client{
			Timeout: modelRequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (model *OpenAIModel) Complete(ctx context.Context, messages []ModelMessage, tools []ToolDefinition) (ModelMessage, error) {
	if model == nil || model.client == nil {
		return ModelMessage{}, errors.New("workspace model is not configured")
	}
	requestBody, err := json.Marshal(struct {
		Model    string           `json:"model"`
		Messages []ModelMessage   `json:"messages"`
		Tools    []ToolDefinition `json:"tools,omitempty"`
	}{Model: model.model, Messages: messages, Tools: tools})
	if err != nil {
		return ModelMessage{}, errors.New("unable to encode workspace model request")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, model.endpoint, bytes.NewReader(requestBody))
	if err != nil {
		return ModelMessage{}, errors.New("unable to construct workspace model request")
	}
	request.Header.Set("Content-Type", "application/json")
	if model.apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+model.apiKey)
	}
	response, err := model.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ModelMessage{}, ctx.Err()
		}
		return ModelMessage{}, errors.New("workspace model request failed")
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return ModelMessage{}, errors.New("workspace model returned an unsuccessful status")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxModelResponseBytes+1))
	if ctx.Err() != nil {
		return ModelMessage{}, ctx.Err()
	}
	if err != nil || len(body) > maxModelResponseBytes {
		return ModelMessage{}, errors.New("unable to read workspace model response within limits")
	}
	var decoded struct {
		Choices []struct {
			Message      ModelMessage `json:"message"`
			FinishReason string       `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(body, &decoded) != nil || len(decoded.Choices) != 1 || decoded.Choices[0].Message.Role != "assistant" {
		return ModelMessage{}, errors.New("workspace model returned an invalid response")
	}
	choice := decoded.Choices[0]
	if choice.FinishReason == "length" || choice.FinishReason == "content_filter" {
		return ModelMessage{}, errors.New("workspace model did not complete its response")
	}
	return choice.Message, nil
}
