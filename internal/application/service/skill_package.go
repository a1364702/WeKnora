package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// SkillPackageQuery 中的资料范围只约束关联查询；工作空间权限决定能否读包。
type SkillPackageQuery struct {
	Name, KnowledgeBaseID, DocumentID, PackageID string
	AllowedKnowledgeBaseIDs                      []string
}

type SkillPackageView struct {
	ID          string                             `json:"id"`
	Name        string                             `json:"name"`
	Description string                             `json:"description,omitempty"`
	Version     string                             `json:"version,omitempty"`
	Revision    int64                              `json:"revision"`
	UpdatedAt   time.Time                          `json:"updated_at"`
	References  []repository.SkillPackageReference `json:"references"`
}

func skillPackageView(cat *types.TenantSkillCatalogEntity, refs []repository.SkillPackageReference) SkillPackageView {
	if refs == nil {
		refs = []repository.SkillPackageReference{}
	}
	return SkillPackageView{
		ID: cat.ID, Name: cat.Name, Description: cat.Description,
		Version: cat.Version, Revision: cat.Revision, UpdatedAt: cat.UpdatedAt, References: refs,
	}
}

// ListSkillPackages 返回当前空间内的目录条目，不包含没有持久化目录 ID 的安装记录。
func (s *TenantSkillService) ListSkillPackages(
	ctx context.Context, tenantID uint64, query SkillPackageQuery,
) ([]SkillPackageView, error) {
	out := []SkillPackageView{}
	if tenantID == 0 || (query.AllowedKnowledgeBaseIDs != nil && len(query.AllowedKnowledgeBaseIDs) == 0) {
		return out, nil
	}
	var rows []*types.TenantSkillCatalogEntity
	if query.PackageID != "" {
		row, err := s.skills.GetCatalog(ctx, tenantID, query.PackageID)
		if err != nil || row == nil {
			return out, err
		}
		rows = append(rows, row)
	} else {
		var err error
		rows, err = s.skills.ListCatalogsByTenant(ctx, tenantID)
		if err != nil || len(rows) == 0 {
			return out, err
		}
	}

	requireReference := query.KnowledgeBaseID != "" || query.DocumentID != "" || query.AllowedKnowledgeBaseIDs != nil
	byPackage := make(map[string][]repository.SkillPackageReference)
	if requireReference || query.PackageID != "" {
		refs, err := s.packageStore.ListSkillPackageReferences(ctx, tenantID, query.PackageID,
			query.KnowledgeBaseID, query.DocumentID, query.AllowedKnowledgeBaseIDs)
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			byPackage[ref.SkillPackageID] = append(byPackage[ref.SkillPackageID], ref)
		}
	}
	term := strings.ToLower(strings.TrimSpace(query.Name))
	for _, row := range rows {
		if row == nil || (requireReference && len(byPackage[row.ID]) == 0) {
			continue
		}
		if !strings.Contains(strings.ToLower(row.Name), term) && !strings.Contains(strings.ToLower(row.Description), term) {
			continue
		}
		out = append(out, skillPackageView(row, byPackage[row.ID]))
	}
	return out, nil
}

type SkillPackageInspection struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Version     string            `json:"version"`
	FileCount   int               `json:"file_count"`
	Existing    *SkillPackageView `json:"existing,omitempty"`
}

// InspectSkillPackage 校验 ZIP 并返回确认所需的信息，不写入目录或文件服务。
func (s *TenantSkillService) InspectSkillPackage(
	ctx context.Context, tenantID uint64, archive []byte,
) (*SkillPackageInspection, error) {
	bundle, err := ParseSkillBundle(archive)
	if err != nil {
		return nil, err
	}
	response := &SkillPackageInspection{
		Name: bundle.Name, Description: bundle.Description, Version: bundle.Version, FileCount: len(bundle.Files),
	}
	existing, err := s.skills.GetCatalogByName(ctx, tenantID, bundle.Name)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		view := skillPackageView(existing, nil)
		response.Existing = &view
	}
	return response, nil
}

// SaveSkillPackage 导入 ZIP 到文件目录。显式指定替换 ID 时保留关联和已有链接。
func (s *TenantSkillService) SaveSkillPackage(
	ctx context.Context, tenantID uint64, archive []byte, replaceID, kbID string,
) (*SkillPackageView, error) {
	bundle, err := ParseSkillBundle(archive)
	if err != nil {
		return nil, err
	}
	var previous *types.TenantSkillCatalogEntity
	if replaceID == "" {
		existing, lookupErr := s.skills.GetCatalogByName(ctx, tenantID, bundle.Name)
		if lookupErr != nil {
			return nil, lookupErr
		}
		if existing != nil {
			return nil, apperrors.NewConflictError("a skill package with this name already exists")
		}
	} else {
		previous, err = s.getSkillPackage(ctx, tenantID, replaceID)
		if err != nil {
			return nil, err
		}
	}
	return s.saveSkillPackageFiles(ctx, tenantID, previous, bundle.Files, nil, archive, kbID)
}

// SetSkillPackageReference 在已授权的资料上写入手动关系；库、文档和包必须在同一个空间。
func (s *TenantSkillService) SetSkillPackageReference(
	ctx context.Context, tenantID uint64, packageID, kbID, documentID string, linked bool,
) error {
	err := s.packageStore.SetSkillPackageReference(ctx, tenantID, packageID, kbID, documentID, linked)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apperrors.NewNotFoundError("skill package or target not found")
	}
	return err
}

func (s *TenantSkillService) getSkillPackage(ctx context.Context, tenantID uint64, id string) (*types.TenantSkillCatalogEntity, error) {
	row, err := s.skills.GetCatalog(ctx, tenantID, id)
	if err == nil && row == nil {
		err = apperrors.NewNotFoundError("skill package does not exist or is not accessible")
	}
	return row, err
}

// DownloadSkillPackage 返回原始 ZIP，不向调用者暴露存储路径。调用方负责检查端点或网页权限。
func (s *TenantSkillService) DownloadSkillPackage(ctx context.Context, tenantID uint64, id string) (string, []byte, error) {
	row, err := s.getSkillPackage(ctx, tenantID, id)
	if err != nil {
		return "", nil, err
	}
	archive, err := s.catalogBundleArchive(ctx, tenantID, row)
	return row.Name, archive, err
}

// ListSkillPackageFiles 列出包根目录下的相对路径，不依赖沙箱。
func (s *TenantSkillService) ListSkillPackageFiles(ctx context.Context, tenantID uint64, id string) ([]SkillFileEntry, error) {
	row, err := s.getSkillPackage(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	entries, err := s.packageStore.ListSkillPackageRevisionFiles(ctx, tenantID, id, row.Revision)
	if err != nil {
		return nil, err
	}
	if len(entries) != 0 {
		files := make([]SkillFileEntry, 0, len(entries))
		for _, entry := range entries {
			files = append(files, SkillFileEntry{Path: entry.Path, Size: entry.Size})
		}
		return files, nil
	}
	archive, err := s.catalogBundleArchive(ctx, tenantID, row)
	if err != nil {
		return nil, err
	}
	return listSkillZipFiles(archive)
}

// ReadSkillPackageFile 仅提供限长文本预览，二进制内容通过 ZIP 下载。
func (s *TenantSkillService) ReadSkillPackageFile(ctx context.Context, tenantID uint64, id, relativePath string) (*SkillFileContent, error) {
	clean, err := safeSkillFilePath(relativePath)
	if err != nil {
		return nil, apperrors.NewBadRequestError(err.Error())
	}
	row, err := s.getSkillPackage(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	entries, err := s.packageStore.ListSkillPackageRevisionFiles(ctx, tenantID, id, row.Revision)
	if err != nil {
		return nil, err
	}
	var body []byte
	if len(entries) == 0 {
		archive, lookupErr := s.catalogBundleArchive(ctx, tenantID, row)
		if lookupErr != nil {
			return nil, lookupErr
		}
		body, err = readSkillZipFile(archive, clean)
	} else {
		err = errSkillFileMissing
		for _, entry := range entries {
			if entry.Path == clean {
				body, err = s.readSkillPackageContent(ctx, tenantID, entry)
				break
			}
		}
	}
	if errors.Is(err, errSkillFileMissing) {
		return nil, apperrors.NewNotFoundError("skill file not found")
	}
	if err != nil {
		return nil, err
	}
	file := projectSkillFileContent(clean, body)
	if file.Encoding != skillFileEncodingUTF8 {
		file = &SkillFileContent{Path: clean, Size: int64(len(body)), Encoding: skillFileEncodingBinary, Binary: true}
	}
	return file, nil
}
