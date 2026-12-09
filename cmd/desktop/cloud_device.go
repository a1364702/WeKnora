//go:build !bindings

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/pkg/browser"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// CloudApp 仅向云端工作区界面暴露设备接入和项目目录授权，不暴露 Lite 设置。
type CloudApp struct {
	ctx    context.Context // Wails 窗口上下文，仅用于显示本机目录选择器。
	device *cloudDevice    // 当前窗口的设备生命周期与授权存储。
}

type cloudDevice struct {
	target  *url.URL     // 启动时确定的云端地址，不接受桥接调用方指定的目标。
	client  *http.Client // 复用设备客户端的 HTTPS 传输和禁止重定向策略。
	profile string       // 按云端地址隔离的本机配置目录；设备状态文件不保存令牌。
	turns   *desktopTurnWorker

	mu     sync.Mutex        // 保护 active 及其可变字段：token、credential、state、status。
	active *cloudDeviceLogin // 每个窗口只认可当前账号和工作区的设备连接。

	pickingDir atomic.Bool // 不持锁等待系统选择器；同时只允许一次目录授权流程。
}

type cloudDeviceLogin struct {
	ctx    context.Context    // 切换账号或退出时取消正在进行的注册、心跳和任务请求。
	cancel context.CancelFunc // 取消后由同一个工作协程尝试断开设备。
	done   chan struct{}      // 工作协程结束信号，退出时只等待有限时间。

	user   string // 网页声明的账号，注册成功后仍须与服务器回执匹配。
	tenant string // 工作区 ID，用于注册请求、回执和本机状态文件隔离。

	token      string           // 网页访问令牌只用于注册；刷新时原位更新。
	credential string           // 内存中的设备凭据，只用于设备接口，不返回网页。
	state      cloudDeviceState // 当前设备 ID 与本机目录授权的快照。
	status     string           // 桥接状态；只有 online 才向当前范围返回设备 ID。
}

type cloudDeviceStatus struct {
	ID     string `json:"id"`     // 仅对匹配的在线连接返回。
	Status string `json:"status"` // 界面用于区分连接、认证和权限等状态。
}

type cloudDeviceState struct {
	ID              string                                  `json:"device_id"`                  // 同一账号、工作区和安装的设备标识。
	Grants          map[string]desktopFolderGrant           `json:"folder_grants"`              // 既有绑定按项目 ID 保存。
	DirectoryGrants map[string]desktopProjectDirectoryGrant `json:"directory_grants,omitempty"` // 新目录按授权代次保存。
}

type desktopFolderGrant struct {
	Path      string `json:"path"`       // 系统目录选择器返回的本机路径，不发送到云端。
	Identity  string `json:"identity"`   // 选中目录的卷和文件身份，防止目录替换后继承授权。
	BindingID string `json:"binding_id"` // 必须与该次绑定的云端任务完全匹配。
	Pending   bool   `json:"pending"`    // 未收到登记回执；再次选择同一目录时沿用同一组 ID。
}

type desktopFolderProject struct {
	ProjectID string `json:"project_id"` // 云端确认创建的项目 ID，供界面选中项目。
	DeviceID  string `json:"device_id"`  // 该项目绑定的本机设备 ID。
	Name      string `json:"name"`       // 目录的末级名称。
}

func newDeviceHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
		// 避免登录令牌和设备凭据随跳转发送，即使目标仍在同一站点。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// OpenCloudInBrowser 仅打开启动时配置的服务端，交给系统浏览器进行单点登录，不向桌面回传会话。
func (app *CloudApp) OpenCloudInBrowser() error {
	return browser.OpenURL(app.device.target.String())
}

// SyncCloudDevice 用访问令牌注册受限设备，不把网页传入的账号和工作区视为授权。
// 工作协程须核对服务器回执；同一范围内刷新令牌不重启已连接的设备。
func (app *CloudApp) SyncCloudDevice(token, user, tenant string) {
	if token == "" || strings.ContainsAny(token, " \t\r\n") || user == "" {
		return
	}
	if tenantID, err := strconv.ParseUint(tenant, 10, 64); err != nil || tenantID == 0 {
		return
	}

	device := app.device
	device.mu.Lock()
	defer device.mu.Unlock()
	if active := device.active; active != nil {
		if active.user == user && active.tenant == tenant {
			active.token = token
			return
		}
		active.cancel()
	}

	ctx, cancel := context.WithCancel(context.Background())
	login := &cloudDeviceLogin{
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
		user:   user,
		tenant: tenant,
		token:  token,
		status: "connecting",
	}
	device.active = login
	go device.run(login)
}

// GetCloudDeviceStatus 仅向当前账号和空间返回本机接入状态，不返回设备凭据。
func (app *CloudApp) GetCloudDeviceStatus(user, tenant string) cloudDeviceStatus {
	device := app.device
	device.mu.Lock()
	defer device.mu.Unlock()
	active := device.active
	if active == nil || active.user != user || active.tenant != tenant {
		return cloudDeviceStatus{Status: "connecting"}
	}
	result := cloudDeviceStatus{Status: active.status}
	if active.status == "online" {
		result.ID = active.state.ID
	}
	return result
}

// EndCloudDevice 在退出登录或关闭窗口时立即清除桥接的活动连接并停止认领。
// 断开请求是尽力而为，断网时由服务器租约收回权限。
func (app *CloudApp) EndCloudDevice() {
	device := app.device
	device.mu.Lock()
	login := device.active
	device.active = nil
	if login != nil {
		login.cancel()
	}
	device.mu.Unlock()

	if login != nil {
		select {
		case <-login.done:
		case <-time.After(2 * time.Second):
		}
	}
}

// CreateDesktopFolderProject 仅接受用户在系统选择器中明确选择的目录，取消时返回空结果。
// 授权只覆盖该项目绑定的只读操作；云端收到末级目录名和标识，不收到本机路径或目录身份。
func (app *CloudApp) CreateDesktopFolderProject() (*desktopFolderProject, error) {
	if !localProjectReadsAvailable || app.ctx == nil {
		return nil, errors.New("当前客户端不支持从本机文件夹创建云端项目")
	}
	device := app.device
	device.mu.Lock()
	login := device.active
	ready := login != nil && login.status == "online" && login.credential != ""
	device.mu.Unlock()
	if !ready {
		return nil, errors.New("电脑尚未连接服务器，无法创建本机项目")
	}
	if !device.pickingDir.CompareAndSwap(false, true) {
		return nil, errors.New("目录选择器已打开")
	}
	defer device.pickingDir.Store(false)

	selected, err := pickProjectDirectory(app.ctx)
	if selected == nil || err != nil {
		return nil, err
	}
	name := filepath.Base(selected.Path)

	// 选择器打开期间账号可能变化；核对同一个连接后才能保存本机授权。
	device.mu.Lock()
	if device.active != login || login.credential == "" {
		device.mu.Unlock()
		return nil, errors.New("登录账号或设备连接已变化")
	}
	credential, deviceID := login.credential, login.state.ID
	var projectID string
	var grant desktopFolderGrant
	// 先落盘再请求创建，回执丢失时可用同一项目和绑定 ID 重试，不重复创建。
	for existingID, saved := range login.state.Grants {
		if saved.Pending && saved.Identity == selected.Identity && strings.EqualFold(saved.Path, selected.Path) &&
			uuid.Validate(existingID) == nil && uuid.Validate(saved.BindingID) == nil {
			projectID, grant = existingID, saved
			break
		}
	}
	if projectID == "" {
		projectID = uuid.NewString()
		grant = *selected
		grant.BindingID = uuid.NewString()
		if err := device.saveGrant(login, projectID, grant); err != nil {
			device.mu.Unlock()
			return nil, errors.New("无法保存本机目录授权，项目未创建")
		}
	}
	device.mu.Unlock()

	var response struct {
		Data struct {
			ProjectID string `json:"project_id"`
			BindingID string `json:"binding_id"`
		} `json:"data"`
	}
	input := map[string]string{
		"project_id": projectID,
		"binding_id": grant.BindingID,
		"name":       name,
	}
	status, err := device.request(login.ctx, http.MethodPost, "devices/folder-projects", credential, "", input, &response)
	if err != nil || (status != http.StatusOK && status != http.StatusCreated) ||
		response.Data.ProjectID != projectID || response.Data.BindingID != grant.BindingID {
		return nil, errors.New("未收到项目创建确认，可以重新选择同一目录重试")
	}

	device.mu.Lock()
	defer device.mu.Unlock()
	if device.active != login || login.state.ID != deviceID {
		return nil, errors.New("项目已创建，但登录账号或设备连接已变化")
	}
	grant.Pending = false
	_ = device.saveGrant(login, projectID, grant)
	return &desktopFolderProject{ProjectID: projectID, DeviceID: deviceID, Name: name}, nil
}

func pickProjectDirectory(ctx context.Context) (*desktopFolderGrant, error) {
	dir, err := wailsruntime.OpenDirectoryDialog(ctx, wailsruntime.OpenDialogOptions{
		Title: "选择要在此项目中共享的只读目录",
	})
	if dir == "" || err != nil {
		return nil, err
	}
	dir = filepath.Clean(dir)
	folder, err := openProjectFolder(dir, "")
	if err != nil {
		return nil, err
	}
	defer folder.close()
	return &desktopFolderGrant{Path: dir, Identity: folder.identity, Pending: true}, nil
}

func (device *cloudDevice) statePath(login *cloudDeviceLogin) string {
	return filepath.Join(device.profile, fmt.Sprintf("device-%x.json", sha256.Sum256([]byte(login.user+"\x00"+login.tenant))))
}

func (device *cloudDevice) save(login *cloudDeviceLogin, state cloudDeviceState) error {
	if err := os.MkdirAll(device.profile, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}

	// 在同一目录写完临时文件再替换，避免读到写了一半的授权状态。
	file, err := os.CreateTemp(device.profile, "device-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(file.Name(), device.statePath(login))
}

// saveGrant 由持锁调用方使用，只有写盘成功才更新领取任务使用的快照。
func (device *cloudDevice) saveGrant(login *cloudDeviceLogin, projectID string, grant desktopFolderGrant) error {
	state := login.state
	state.Grants = maps.Clone(login.state.Grants)
	state.Grants[projectID] = grant
	if err := device.save(login, state); err != nil {
		return err
	}
	login.state = state
	return nil
}

func (device *cloudDevice) request(ctx context.Context, method, endpoint, bearer, tenant string, input, output any) (int, error) {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}

	request, err := http.NewRequestWithContext(ctx, method, device.target.JoinPath("api/v1", endpoint).String(), body)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Content-Type", "application/json")
	if endpoint == "devices/project-jobs/claim" {
		request.Header.Set("X-WeKnora-Directory-Jobs", "1")
	}
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	if tenant != "" {
		request.Header.Set("X-Tenant-ID", tenant)
	}

	response, err := device.client.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if output != nil {
		switch response.StatusCode {
		case http.StatusOK, http.StatusCreated, http.StatusConflict, http.StatusUnauthorized:
			err = json.NewDecoder(io.LimitReader(response.Body, 16<<10)).Decode(output)
		}
	}
	return response.StatusCode, err
}

// run 串行推进注册、续租和任务认领；凭据失效后回到注册，不在本机自行延长服务器租约。
func (device *cloudDevice) run(login *cloudDeviceLogin) {
	defer close(login.done)
	var cached cloudDeviceState
	if data, err := os.ReadFile(device.statePath(login)); err == nil {
		_ = json.Unmarshal(data, &cached)
	}
	if cached.Grants == nil {
		cached.Grants = make(map[string]desktopFolderGrant)
	}
	name, _ := os.Hostname()
	if name == "" {
		name = "WeKnora Desktop"
	}

	var credential string
	var stopTurns context.CancelFunc
	// 登录上下文可能已取消，离线通知用独立的短超时，不能阻塞窗口退出。
	defer func() {
		if stopTurns != nil {
			stopTurns()
		}
		if credential != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			_, _ = device.request(ctx, http.MethodPost, "devices/disconnect", credential, "", struct{}{}, nil)
		}
	}()

	var nextHeartbeat time.Time
	var nextRegistration time.Time
	var sequence int64 = 1
	for login.ctx.Err() == nil {
		// 已知设备 ID 用于恢复同一设备；服务器若返回新 ID，不沿用旧设备的授权。
		if credential == "" && !time.Now().Before(nextRegistration) {
			device.mu.Lock()
			token := login.token
			if login.state.ID != "" {
				cached = login.state
			}
			device.mu.Unlock()

			var registered struct {
				Data struct {
					Device     struct{ ID string } `json:"device"`
					Credential string              `json:"credential"`
					User       string              `json:"user_id"`
					Tenant     json.Number         `json:"tenant_id"`
				} `json:"data"`
			}
			input := map[string]string{"name": name}
			if uuid.Validate(cached.ID) == nil {
				input["device_id"] = cached.ID
			}
			status, err := device.request(login.ctx, http.MethodPost, "devices/register", token, login.tenant, input, &registered)
			data := registered.Data
			if err == nil && status == http.StatusCreated && data.User == login.user &&
				data.Tenant.String() == login.tenant && uuid.Validate(data.Device.ID) == nil &&
				strings.HasPrefix(data.Credential, "wd2_") {
				credential, sequence = data.Credential, 1
				if cached.ID != "" && cached.ID != data.Device.ID {
					cached.Grants = make(map[string]desktopFolderGrant)
					cached.DirectoryGrants = nil
				}
				cached.ID = data.Device.ID
				device.mu.Lock()
				if device.active != login || login.ctx.Err() != nil {
					device.mu.Unlock()
					return
				}
				login.credential, login.state = credential, cached
				_ = device.save(login, login.state)
				device.mu.Unlock()
				nextHeartbeat = time.Now()
			} else {
				state := "failed"
				switch status {
				case http.StatusUnauthorized, http.StatusNotFound, http.StatusMethodNotAllowed:
					// 旧服务端也可能返回 401；无凭据探测只用于区分接口不可用与登录失败。
					var probe struct{ Error string }
					probeStatus, _ := device.request(login.ctx, http.MethodPost, "devices/heartbeat", "", "", struct{}{}, &probe)
					if probeStatus == http.StatusNotFound || (probeStatus == http.StatusUnauthorized && probe.Error == "Unauthorized: missing authentication") {
						state = "unavailable"
					} else if status == http.StatusUnauthorized {
						state = "authentication"
					}
				case http.StatusForbidden:
					state = "permission"
				}
				device.mu.Lock()
				login.status = state
				device.mu.Unlock()
				nextRegistration = time.Now().Add(15 * time.Second)
			}
		}

		if credential != "" && !time.Now().Before(nextHeartbeat) {
			status, err := device.request(login.ctx, http.MethodPost, "devices/heartbeat", credential, "", map[string]int64{"sequence": sequence}, nil)
			if err == nil && status == http.StatusNoContent {
				device.mu.Lock()
				login.status = "online"
				device.mu.Unlock()
				sequence++
				nextHeartbeat = time.Now().Add(20 * time.Second)
				if stopTurns == nil && device.turns != nil {
					stopTurns = device.turns.start(login.ctx, credential)
				}
			} else if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusConflict {
				if stopTurns != nil {
					stopTurns()
					stopTurns = nil
				}
				device.mu.Lock()
				login.credential = ""
				login.status = "connecting"
				device.mu.Unlock()
				credential = ""
			} else {
				device.mu.Lock()
				login.status = "failed"
				device.mu.Unlock()
			}
		}

		if credential != "" && login.ctx.Err() == nil {
			device.runOneFolderJob(login, credential)
		}

		select {
		case <-login.ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (device *cloudDevice) runOneFolderJob(login *cloudDeviceLogin, credential string) {
	var claim struct {
		Data struct {
			ID          string `json:"id"`
			ProjectID   string `json:"project_id"`
			BindingID   string `json:"binding_id"`   // 必须与本机为该项目保存的绑定代次一致。
			DirectoryID string `json:"directory_id"` // 新目录授权代次；旧绑定任务缺省。
			Path        string `json:"path"`         // 服务端给出的相对路径，交由平台文件策略验证。
			Operation   string `json:"operation"`    // 只处理 read、list；空值仍按已有读任务处理。
		} `json:"data"`
	}
	status, err := device.request(login.ctx, http.MethodPost, "devices/project-jobs/claim", credential, "", map[string][]string{"operations": {"read", "list"}}, &claim)
	job := claim.Data
	if err != nil || status != http.StatusOK || uuid.Validate(job.ID) != nil || uuid.Validate(job.ProjectID) != nil {
		return
	}

	// 云端任务不是本机授权：连接、项目、绑定代次、目录身份均匹配才执行。
	device.mu.Lock()
	var grant desktopFolderGrant
	if device.active == login && login.credential == credential {
		grant = login.state.projectFolderGrant(job.ProjectID, job.DirectoryID, job.BindingID)
	}
	device.mu.Unlock()

	result := map[string]any{"status": "failed"}
	if grant.Path != "" && login.ctx.Err() == nil {
		folder, err := openProjectFolder(grant.Path, grant.Identity)
		if err == nil {
			defer folder.close()
			switch job.Operation {
			case "", "read":
				if content, ok := folder.read(job.Path); ok {
					result = map[string]any{"status": "completed", "content": content}
				}
			case "list":
				if entries, truncated, ok := folder.list(job.Path); ok {
					result = map[string]any{"status": "completed", "entries": entries, "truncated": truncated}
				}
			}
		}
	}
	_, _ = device.request(login.ctx, http.MethodPost, "devices/project-jobs/"+job.ID+"/result", credential, "", result, nil)
}
