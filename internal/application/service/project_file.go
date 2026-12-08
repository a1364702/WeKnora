package service

import (
	"context"
	"errors"
	"io"
	"mime/multipart"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/storageurl"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ProjectFileService 管理个人云项目的持久文件，独立于会话和沙箱。
type ProjectFileService struct {
	// db 保存按项目归档的文件元数据。
	db *gorm.DB
	// sessions 提供基于当前账号和空间的项目归属校验。
	sessions interfaces.SessionService
	// storage 按空间策略选存储实例，下载时沿用原实例。
	storage interfaces.StorageBackendResolver
	// catalog 通过服务端资源引用查找实际存储实例和路径。
	catalog interfaces.ResourceCatalog
}

// NewProjectFileService 接入现有项目权限和空间存储。
func NewProjectFileService(db *gorm.DB, sessions interfaces.SessionService, storage interfaces.StorageBackendResolver, catalog interfaces.ResourceCatalog) *ProjectFileService {
	return &ProjectFileService{db: db, sessions: sessions, storage: storage, catalog: catalog}
}

// CloudProject 只返回本人在当前空间的云端项目，避免公开别人的项目类型。
func (svc *ProjectFileService) CloudProject(ctx context.Context, projectID string) (*types.Project, error) {
	project, err := svc.sessions.GetOwnedProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if project.StorageMode != types.ProjectStorageCloud {
		return nil, apperrors.NewNotFoundError("project not found")
	}
	return project, nil
}

// List 返回已通过 CloudProject 校验的项目文件列表。
func (svc *ProjectFileService) List(ctx context.Context, project *types.Project) ([]types.ProjectFile, error) {
	items := make([]types.ProjectFile, 0)
	err := svc.db.WithContext(ctx).Where("project_id = ?", project.ID).
		Order("created_at DESC, id DESC").Find(&items).Error
	return items, err
}

// Upload 将文件持久化到已校验的云项目，客户端文件名只用作显示。
func (svc *ProjectFileService) Upload(ctx context.Context, project *types.Project, header *multipart.FileHeader) (*types.ProjectFile, error) {
	name := strings.TrimSpace(path.Base(strings.ReplaceAll(header.Filename, "\\", "/")))
	if name == "" || name == "." || name == ".." || name == "/" || len(name) > 255 ||
		!utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return nil, apperrors.NewBadRequestError("invalid file name")
	}
	tenant, ok := types.TenantInfoFromContext(ctx)
	if !ok || tenant.ID != project.TenantID {
		return nil, apperrors.NewForbiddenError("project workspace context missing")
	}
	bindings, ok := svc.catalog.(interfaces.ResourceStorageBindingResolver)
	if !ok {
		return nil, apperrors.NewServiceUnavailableError("project file storage unavailable")
	}
	storage, _, err := svc.storage.ResolveFileService(ctx, tenant, "", "", storageurl.LocalStorageBaseDir())
	if err != nil {
		logger.Warnf(ctx, "project upload storage unavailable: %v", err)
		return nil, apperrors.NewServiceUnavailableError("project file storage unavailable")
	}
	item := &types.ProjectFile{ID: uuid.NewString(), ProjectID: project.ID, Name: name, Size: header.Size}
	scope := path.Join(utils.ProjectFileStoragePrefix, project.ID, item.ID)
	ctx = filesvc.WithProjectFileAccess(ctx, project.ID)
	// 存储对象采用服务端文件名和类型，避免上传名或上传头影响对象路径与内容解释。
	header.Filename = "blob"
	header.Header.Set("Content-Type", "application/octet-stream")
	ref, err := storage.SaveFile(ctx, header, project.TenantID, scope)
	if err != nil {
		logger.Warnf(ctx, "project file write failed: project=%s err=%v", project.ID, err)
		return nil, apperrors.NewServiceUnavailableError("could not store project file")
	}
	item.StorageRef = ref
	if _, err = bindings.ResolveStorageBinding(ctx, ref); err == nil {
		err = svc.db.WithContext(ctx).Create(item).Error
	}
	if err != nil {
		// 记录失败或请求已断开时，尽力清理已经持久化的字节和存储记录。
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if deleteErr := storage.DeleteFile(cleanup, ref); deleteErr != nil {
			logger.Warnf(cleanup, "project upload cleanup failed: file=%s err=%v", item.ID, deleteErr)
		}
		return nil, err
	}
	return item, nil
}

// Open 仅从已校验项目的文件记录定位存储，不接收客户端路径。
func (svc *ProjectFileService) Open(ctx context.Context, project *types.Project, fileID string) (*types.ProjectFile, io.ReadCloser, error) {
	notFound := apperrors.NewNotFoundError("project file not found")
	if _, err := uuid.Parse(fileID); err != nil {
		return nil, nil, notFound
	}
	var item types.ProjectFile
	err := svc.db.WithContext(ctx).Where("project_id = ? AND id = ?", project.ID, fileID).Take(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, notFound
	}
	if err != nil {
		return nil, nil, err
	}
	resource, err := svc.catalog.Resolve(ctx, item.StorageRef)
	if err != nil || resource.TenantID != project.TenantID || resource.StorageBackendID == "" || resource.State != types.ResourceStateActive {
		return nil, nil, notFound
	}
	if scope, private := utils.ProjectFileStorageScope(resource.PhysicalPath); !private || scope != project.ID {
		return nil, nil, notFound
	}
	tenant, ok := types.TenantInfoFromContext(ctx)
	if !ok || tenant.ID != project.TenantID {
		return nil, nil, notFound
	}
	storage, _, err := svc.storage.ResolveFileService(ctx, tenant, resource.StorageBackendID, resource.Provider, storageurl.LocalStorageBaseDir())
	if err != nil {
		logger.Warnf(ctx, "project download storage unavailable: file=%s err=%v", item.ID, err)
		return nil, nil, apperrors.NewServiceUnavailableError("project file storage unavailable")
	}
	reader, err := storage.GetFile(filesvc.WithProjectFileAccess(ctx, project.ID), item.StorageRef)
	if err != nil {
		logger.Warnf(ctx, "project file read failed: file=%s err=%v", item.ID, err)
		return nil, nil, notFound
	}
	return &item, reader, nil
}
