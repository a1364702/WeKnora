package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CreateSkillPackage 创建工作空间的独立技能包，SKILL.md 提供包名、简介和版本。
func (s *TenantSkillService) CreateSkillPackage(ctx context.Context, tenantID uint64, files map[string]string) (*SkillPackageView, error) {
	contents := make(map[string][]byte, len(files))
	for path, content := range files {
		contents[path] = []byte(content)
	}
	return s.saveSkillPackageFiles(ctx, tenantID, nil, contents, nil, nil, "")
}

// UpdateSkillPackage 在一个修订中提交文件修改，未改动的文件沿用原存储对象。
func (s *TenantSkillService) UpdateSkillPackage(ctx context.Context, tenantID uint64, id string, update types.SkillPackageUpdate) (*SkillPackageView, error) {
	if update.Revision < 0 || len(update.Files)+len(update.DeleteFiles) == 0 {
		return nil, apperrors.NewBadRequestError("provide the current revision and at least one file change")
	}
	row, err := s.getSkillPackage(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if row.Revision != update.Revision {
		return nil, skillPackageRevisionConflict()
	}
	files, refs, err := s.loadSkillPackageContents(ctx, row)
	if err != nil {
		return nil, err
	}
	for _, path := range update.DeleteFiles {
		if !validSkillPackagePath(path) || path == "SKILL.md" {
			return nil, apperrors.NewBadRequestError("invalid file deletion; SKILL.md is required")
		}
		if _, changed := update.Files[path]; changed {
			return nil, apperrors.NewBadRequestError("the same file cannot be changed and deleted")
		}
		if _, exists := files[path]; !exists {
			return nil, apperrors.NewNotFoundError("skill file not found: " + path)
		}
		delete(files, path)
		delete(refs, path)
	}
	for path, content := range update.Files {
		if !bytes.Equal(files[path], []byte(content)) {
			delete(refs, path)
		}
		files[path] = []byte(content)
	}
	return s.saveSkillPackageFiles(ctx, tenantID, row, files, refs, nil, "")
}

func validSkillPackagePath(path string) bool {
	clean, err := safeSkillFilePath(path)
	return err == nil && clean == path && len(path) <= 1024 && !strings.Contains(path, ":") && validateSkillEntryName(path) == nil
}

func skillPackageRevisionConflict() error {
	return apperrors.NewConflictError("skill package revision changed; reload the package before editing")
}

func (s *TenantSkillService) loadSkillPackageContents(ctx context.Context, row *types.TenantSkillCatalogEntity) (map[string][]byte, map[string]repository.SkillPackageFile, error) {
	entries, err := s.packageStore.ListSkillPackageRevisionFiles(ctx, row.TenantID, row.ID, row.Revision)
	if err != nil {
		return nil, nil, err
	}
	refs := make(map[string]repository.SkillPackageFile, len(entries))
	if len(entries) == 0 {
		archive, err := s.catalogBundleArchive(ctx, row.TenantID, row)
		if err != nil {
			return nil, nil, err
		}
		bundle, err := ParseSkillBundle(archive)
		if err != nil {
			return nil, nil, err
		}
		return bundle.Files, refs, nil
	}
	files := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		body, err := s.readSkillPackageContent(ctx, row.TenantID, entry)
		if err != nil {
			return nil, nil, err
		}
		files[entry.Path], refs[entry.Path] = body, entry
	}
	return files, refs, nil
}

func (s *TenantSkillService) readSkillPackageContent(ctx context.Context, tenantID uint64, file repository.SkillPackageFile) ([]byte, error) {
	fs, err := s.fileServiceForTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	r, err := fs.GetFile(ctx, file.StorageRef)
	if err != nil {
		return nil, fmt.Errorf("open skill package file: %w", err)
	}
	defer r.Close()
	body, err := io.ReadAll(io.LimitReader(r, maxSkillBundleFileBytes+1))
	if err == nil && int64(len(body)) != file.Size {
		err = fmt.Errorf("stored skill package file has an unexpected size")
	}
	return body, err
}

func (s *TenantSkillService) saveSkillPackageFiles(
	ctx context.Context, tenantID uint64, previous *types.TenantSkillCatalogEntity, files map[string][]byte,
	reuse map[string]repository.SkillPackageFile, archive []byte, kbID string,
) (*SkillPackageView, error) {
	var total int64
	for path, body := range files {
		if !validSkillPackagePath(path) {
			return nil, apperrors.NewBadRequestError("invalid skill package file path: " + path)
		}
		for parent := strings.LastIndexByte(path, '/'); parent >= 0; parent = strings.LastIndexByte(path[:parent], '/') {
			if _, exists := files[path[:parent]]; exists {
				return nil, apperrors.NewBadRequestError("a file cannot also be a directory: " + path[:parent])
			}
		}
		if len(body) > maxSkillBundleFileBytes {
			return nil, apperrors.NewBadRequestError("skill package file exceeds the size limit: " + path)
		}
		total += int64(len(body))
	}
	if len(files) > maxSkillBundleFiles || total > maxSkillBundleTotalBytes {
		return nil, apperrors.NewBadRequestError("skill package exceeds the file count or size limit")
	}
	bundle, err := skillBundleFromFiles(archive, files)
	if err != nil {
		return nil, err
	}
	if archive == nil {
		archive, err = zipSkillFiles(files)
		if err != nil {
			return nil, err
		}
	}
	row := &types.TenantSkillCatalogEntity{ID: uuid.NewString(), TenantID: tenantID, CreatedAt: s.now()}
	if previous != nil {
		*row = *previous
	}
	row.Name, row.Version = bundle.Name, bundle.Version
	row.Description, row.Instructions = bundle.Description, bundle.Instructions
	row.UpdatedAt = s.now()
	fs, err := s.fileServiceForTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	entries := make([]repository.SkillPackageFile, 0, len(files))
	var staged []string
	cleanup := func() {
		cleanCtx, cancel := s.cleanupContext(ctx)
		defer cancel()
		for _, ref := range staged {
			s.deleteBundleBestEffort(cleanCtx, tenantID, ref)
		}
	}
	for path, body := range files {
		if unchanged, ok := reuse[path]; ok {
			entries = append(entries, unchanged)
			continue
		}
		// 存储对象名由服务生成；逻辑路径只写入修订目录。
		ref, err := fs.SaveBytes(ctx, body, tenantID, "skill-file-"+uuid.NewString(), false)
		if err != nil {
			cleanup()
			return nil, err
		}
		staged = append(staged, ref)
		entries = append(entries, repository.SkillPackageFile{Path: path, StorageRef: ref, Size: int64(len(body))})
	}
	// ZIP 是可重新生成的分发副本。现有沙箱用原有归档锁定机制保留安装时的版本。
	_, replaced, err := s.storeCatalogBundle(ctx, tenantID, row, archive, true)
	if err != nil {
		cleanup()
		return nil, err
	}
	if previous == nil || previous.BundleRef != row.BundleRef {
		staged = append(staged, row.BundleRef)
	}
	keepOld, err := s.pinReplacedCatalogBundle(ctx, tenantID, row, replaced)
	if err != nil {
		cleanup()
		return nil, err
	}
	row.BundleSHA256 = skillArchiveSHA256(archive)
	err = s.packageStore.SaveSkillPackageRevision(ctx, row, kbID, previous == nil, entries)
	switch {
	case isSkillNameConflict(err):
		cleanup()
		return nil, apperrors.NewConflictError("a skill package with this name already exists")
	case errors.Is(err, repository.ErrSkillPackageRevisionChanged):
		cleanup()
		return nil, skillPackageRevisionConflict()
	case errors.Is(err, gorm.ErrRecordNotFound):
		cleanup()
		return nil, apperrors.NewNotFoundError("skill package or target not found")
	case err != nil:
		return nil, err
	}
	if replaced.oldRef != "" && !replaced.sameDigest && !keepOld {
		s.deleteBundleBestEffort(ctx, tenantID, replaced.oldRef)
	}
	view := skillPackageView(row, nil)
	return &view, nil
}
