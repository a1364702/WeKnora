package workspaceworker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Client 向固定 HTTPS 服务器发出设备请求，禁止携带令牌跟随跳转。
type Client struct {
	target *url.URL
	http   http.Client
}

// NewClient 创建固定目标的 API 客户端；transport 为 nil 时直接使用系统 TLS 信任链。
func NewClient(server string, transport http.RoundTripper) (*Client, error) {
	target, err := url.Parse(server)
	if err != nil || target.Scheme != "https" || target.Hostname() == "" || target.User != nil ||
		target.RawQuery != "" || target.ForceQuery || target.Fragment != "" {
		return nil, errors.New("workspace device server must be an HTTPS base URL without credentials, query or fragment")
	}
	if transport == nil {
		direct := http.DefaultTransport.(*http.Transport).Clone()
		direct.Proxy = nil
		transport = direct
	}
	return &Client{target: target, http: http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

// Register 使用直接登录令牌为指定的账号和空间登记设备；不接受不匹配的服务端回执。
func (client *Client) Register(ctx context.Context, token, user string, tenant uint64, deviceID, name string) (id, credential string, err error) {
	if strings.TrimSpace(user) == "" || tenant == 0 || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", "", errors.New("worker registration requires a direct-login token and the expected user and tenant IDs")
	}
	input := struct {
		Name string `json:"name"`
		ID   string `json:"device_id,omitempty"`
	}{Name: name, ID: deviceID}
	var reply struct {
		Data struct {
			Device     struct{ ID string } `json:"device"`
			Credential string              `json:"credential"`
			User       string              `json:"user_id"`
			Tenant     uint64              `json:"tenant_id"`
		}
	}
	status, err := client.request(ctx, http.MethodPost, "devices/register", token, tenant, input, &reply)
	if err != nil {
		return "", "", err
	}
	if status != http.StatusCreated {
		return "", "", fmt.Errorf("workspace device registration rejected (HTTP %d)", status)
	}
	data := reply.Data
	if parsed, err := uuid.Parse(data.Device.ID); err != nil || parsed.String() != data.Device.ID ||
		(deviceID != "" && data.Device.ID != deviceID) || data.User != user || data.Tenant != tenant ||
		!strings.HasPrefix(data.Credential, "wd2_") || strings.ContainsAny(data.Credential, " \t\r\n") {
		return "", "", errors.New("workspace device registration did not confirm the expected identity")
	}
	return data.Device.ID, data.Credential, nil
}

// Heartbeat 续租同一设备凭据，不从服务器错误响应中读取或打印敏感信息。
func (client *Client) Heartbeat(ctx context.Context, credential string, sequence int64) error {
	status, err := client.request(ctx, http.MethodPost, "devices/heartbeat", credential, 0, map[string]int64{"sequence": sequence}, nil)
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusConflict {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return fmt.Errorf("workspace heartbeat rejected (HTTP %d)", status)
	}
	return nil
}

// Disconnect 尽力提前结束租约，不阻塞进程退出。
func (client *Client) Disconnect(credential string) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	_, _ = client.request(ctx, http.MethodPost, "devices/disconnect", credential, 0, struct{}{}, nil)
}

func (client *Client) request(ctx context.Context, method, endpoint, bearer string, tenant uint64, input, output any) (int, error) {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, client.target.JoinPath("api/v1", endpoint).String(), body)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Authorization", "Bearer "+bearer)
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if tenant != 0 {
		request.Header.Set("X-Tenant-ID", strconv.FormatUint(tenant, 10))
	}
	response, err := client.http.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, errors.New("workspace device request failed")
	}
	defer response.Body.Close()
	if output != nil && (response.StatusCode == http.StatusOK || response.StatusCode == http.StatusCreated) {
		const limit = 2 << 20
		data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
		if err != nil || len(data) > limit || json.Unmarshal(data, output) != nil {
			return response.StatusCode, errors.New("invalid workspace device response")
		}
	}
	return response.StatusCode, nil
}
