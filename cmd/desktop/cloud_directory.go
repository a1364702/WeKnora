//go:build !bindings

package main

import (
	"errors"
	"maps"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

type desktopProjectDirectoryGrant struct {
	ProjectID string `json:"project_id"`
	desktopFolderGrant
}

type desktopProjectDirectory struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	Online     bool   `json:"online"`
	IsPrimary  bool   `json:"is_primary"`
}

// AddDesktopProjectDirectory 仅接受系统选择器授予的单个目录；桥接调用方不能传入路径。
func (app *CloudApp) AddDesktopProjectDirectory(projectID string) (*desktopProjectDirectory, error) {
	if !localProjectReadsAvailable || app.ctx == nil {
		return nil, errors.New("当前客户端不支持添加本机工作目录")
	}
	if !validDesktopProjectID(projectID) {
		return nil, errors.New("无效的项目 ID")
	}
	device := app.device
	device.mu.Lock()
	login := device.active
	ready := login != nil && login.status == "online" && login.credential != ""
	device.mu.Unlock()
	if !ready {
		return nil, errors.New("电脑尚未连接服务器，无法添加工作目录")
	}
	if !device.pickingDir.CompareAndSwap(false, true) {
		return nil, errors.New("目录选择器已打开")
	}
	defer device.pickingDir.Store(false)

	selected, err := pickProjectDirectory(app.ctx)
	if selected == nil || err != nil {
		return nil, err
	}

	device.mu.Lock()
	if device.active != login || login.status != "online" || login.credential == "" {
		device.mu.Unlock()
		return nil, errors.New("登录账号或设备连接已变化")
	}
	credential, deviceID := login.credential, login.state.ID
	grant := desktopProjectDirectoryGrant{ProjectID: projectID, desktopFolderGrant: *selected}
	for id, saved := range login.state.DirectoryGrants {
		if saved.Pending && saved.ProjectID == projectID && saved.Identity == selected.Identity &&
			strings.EqualFold(saved.Path, selected.Path) && saved.BindingID == id && uuid.Validate(id) == nil {
			grant = saved
			break
		}
	}
	if grant.BindingID == "" {
		grant.BindingID = uuid.NewString()
		// 先持久化本机授权；服务端回执丢失时，重新选择同一目录可重试原代次。
		if err := device.saveDirectoryGrant(login, grant.BindingID, &grant); err != nil {
			device.mu.Unlock()
			return nil, errors.New("无法保存本机目录授权，未添加工作目录")
		}
	}
	device.mu.Unlock()

	name := filepath.Base(grant.Path)
	input := map[string]string{"project_id": projectID, "directory_id": grant.BindingID, "name": name}
	var response struct {
		Data desktopProjectDirectory `json:"data"`
	}
	status, err := device.request(login.ctx, http.MethodPost, "devices/project-directories", credential, "", input, &response)
	device.mu.Lock()
	defer device.mu.Unlock()
	if device.active != login || login.state.ID != deviceID {
		return nil, errors.New("登录账号或设备连接已变化")
	}
	if status == http.StatusConflict || status == http.StatusNotFound {
		_ = device.saveDirectoryGrant(login, grant.BindingID, nil)
		return nil, errors.New("项目不存在，或服务器不接受此目录授权")
	}
	if err != nil || (status != http.StatusCreated && status != http.StatusOK) ||
		response.Data.ID != grant.BindingID || response.Data.Name != name || response.Data.DeviceID != deviceID {
		return nil, errors.New("未收到目录添加确认，可以重新选择同一目录重试")
	}
	grant.Pending = false
	_ = device.saveDirectoryGrant(login, grant.BindingID, &grant)
	return &response.Data, nil
}

// OpenDesktopProjectPrimaryDirectory 仅打开服务器确认由当前设备授权且本机身份仍匹配的主目录。
func (app *CloudApp) OpenDesktopProjectPrimaryDirectory(projectID string) error {
	if !localProjectReadsAvailable {
		return errors.New("当前客户端不支持打开本机工作目录")
	}
	if !validDesktopProjectID(projectID) {
		return errors.New("无效的项目 ID")
	}
	device := app.device
	device.mu.Lock()
	login := device.active
	if login == nil || login.status != "online" || login.credential == "" {
		device.mu.Unlock()
		return errors.New("电脑尚未连接服务器，无法打开工作目录")
	}
	credential, deviceID := login.credential, login.state.ID
	device.mu.Unlock()

	var response struct {
		Data struct {
			DirectoryID string `json:"directory_id"`
			DeviceID    string `json:"device_id"`
			Legacy      bool   `json:"legacy"`
		} `json:"data"`
	}
	status, err := device.request(login.ctx, http.MethodGet, "devices/project-directories/"+projectID+"/primary", credential, "", nil, &response)
	primary := response.Data
	if err != nil || status != http.StatusOK || primary.DeviceID != deviceID || !validDesktopProjectID(primary.DirectoryID) {
		return errors.New("此项目的主目录在当前电脑上不可用")
	}

	device.mu.Lock()
	defer device.mu.Unlock()
	if device.active != login || login.status != "online" || login.credential != credential || login.state.ID != deviceID {
		return errors.New("登录账号或设备连接已变化")
	}
	directoryID := primary.DirectoryID
	if primary.Legacy {
		directoryID = ""
	}
	grant := login.state.projectFolderGrant(projectID, directoryID, primary.DirectoryID)
	if grant.Path == "" {
		return errors.New("当前电脑没有此目录的授权")
	}
	folder, err := openProjectFolder(grant.Path, grant.Identity)
	if err != nil {
		return err
	}
	defer folder.close()
	return folder.browse()
}

func validDesktopProjectID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

// 云端指定的代次只用于查找本机授权，不允许从找不到的新目录回退到原绑定。
func (state cloudDeviceState) projectFolderGrant(projectID, directoryID, bindingID string) desktopFolderGrant {
	var grant desktopFolderGrant
	if directoryID == "" {
		grant = state.Grants[projectID]
	} else if saved := state.DirectoryGrants[directoryID]; saved.ProjectID == projectID && directoryID == bindingID {
		grant = saved.desktopFolderGrant
	}
	if grant.Path == "" || grant.Identity == "" || grant.BindingID == "" || grant.BindingID != bindingID {
		return desktopFolderGrant{}
	}
	return grant
}

func (device *cloudDevice) saveDirectoryGrant(login *cloudDeviceLogin, directoryID string, grant *desktopProjectDirectoryGrant) error {
	state := login.state
	state.DirectoryGrants = maps.Clone(state.DirectoryGrants)
	if state.DirectoryGrants == nil {
		state.DirectoryGrants = make(map[string]desktopProjectDirectoryGrant)
	}
	if grant == nil {
		delete(state.DirectoryGrants, directoryID)
	} else {
		state.DirectoryGrants[directoryID] = *grant
	}
	if err := device.save(login, state); err != nil {
		return err
	}
	login.state = state
	return nil
}
