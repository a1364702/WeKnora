package client

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"time"
)

const skillPackagesPath = "/" + "api/v1/skill-packages"

// SkillPackage describes a saved workspace package independent of sandbox installs.
type SkillPackage struct {
	ID          string                  `json:"id"`
	Name        string                  `json:"name"`
	Version     string                  `json:"version,omitempty"`
	Description string                  `json:"description,omitempty"`
	Revision    int64                   `json:"revision"`
	UpdatedAt   time.Time               `json:"updated_at"`
	References  []SkillPackageReference `json:"references"`
}

// SkillPackageReference identifies a knowledge base or document that uses the package.
type SkillPackageReference struct {
	KnowledgeBaseID   string `json:"knowledge_base_id"`
	KnowledgeBaseName string `json:"knowledge_base_name"`
	DocumentID        string `json:"document_id,omitempty"`
	DocumentName      string `json:"document_name,omitempty"`
	Source            string `json:"source"`
}

// SkillPackageFile is an archive entry with a package-relative path and byte size.
type SkillPackageFile = SandboxSkillFile

// SkillPackageFileContent is a bounded preview; export the archive for binary files or full content.
type SkillPackageFileContent = SandboxSkillFileContent

// SkillPackageUpdate patches text files at the revision last read by the caller.
type SkillPackageUpdate struct {
	Revision    int64             `json:"revision"`
	Files       map[string]string `json:"files,omitempty"`
	DeleteFiles []string          `json:"delete_files,omitempty"`
}

// ListSkillPackages lists packages in the credential's workspace. An empty query lists all packages.
func (c *Client) ListSkillPackages(ctx context.Context, search string) ([]SkillPackage, error) {
	query := url.Values{}
	if search != "" {
		query.Set("q", search)
	}
	return requestSkillPackage[[]SkillPackage](ctx, c, http.MethodGet, skillPackagesPath, nil, query)
}

// GetSkillPackage retrieves package metadata and its references by stable ID.
func (c *Client) GetSkillPackage(ctx context.Context, id string) (*SkillPackage, error) {
	return requestSkillPackage[*SkillPackage](ctx, c, http.MethodGet, skillPackagesPath+"/"+url.PathEscape(id), nil, nil)
}

// ListSkillPackageFiles lists the stored files without opening or running them.
func (c *Client) ListSkillPackageFiles(ctx context.Context, id string) ([]SkillPackageFile, error) {
	return requestSkillPackage[[]SkillPackageFile](ctx, c, http.MethodGet, skillPackagesPath+"/"+url.PathEscape(id)+"/files", nil, nil)
}

// ReadSkillPackageFile returns the server's preview for a package-relative path.
func (c *Client) ReadSkillPackageFile(ctx context.Context, id, path string) (*SkillPackageFileContent, error) {
	query := url.Values{"path": {path}}
	return requestSkillPackage[*SkillPackageFileContent](ctx, c, http.MethodGet, skillPackagesPath+"/"+url.PathEscape(id)+"/file", nil, query)
}

// CreateSkillPackage saves a package built from UTF-8 text files, including SKILL.md.
func (c *Client) CreateSkillPackage(ctx context.Context, files map[string]string) (*SkillPackage, error) {
	body := struct {
		Files map[string]string `json:"files"`
	}{Files: files}
	return requestSkillPackage[*SkillPackage](ctx, c, http.MethodPost, skillPackagesPath+"/files", body, nil)
}

// UpdateSkillPackage rejects stale edits through the server's revision check.
func (c *Client) UpdateSkillPackage(ctx context.Context, id string, update SkillPackageUpdate) (*SkillPackage, error) {
	return requestSkillPackage[*SkillPackage](ctx, c, http.MethodPatch, skillPackagesPath+"/"+url.PathEscape(id), update, nil)
}

// ImportSkillPackage saves the supplied ZIP without extracting it locally. A nonempty
// replaceID replaces that package in place. The caller owns the reader; size is the ZIP size in bytes.
func (c *Client) ImportSkillPackage(ctx context.Context, filename string, archive io.ReaderAt, size int64, replaceID string) (*SkillPackage, error) {
	if archive == nil || size <= 0 {
		return nil, fmt.Errorf("a nonempty skill package archive is required")
	}
	if filename == "" {
		filename = "skill.zip"
	}
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	if replaceID != "" {
		if err := writer.WriteField("replace_id", replaceID); err != nil {
			return nil, err
		}
	}
	if _, err := writer.CreateFormFile("file", filename); err != nil {
		return nil, err
	}
	fileStart := form.Len()
	if err := writer.Close(); err != nil {
		return nil, err
	}
	formBytes := form.Bytes()
	newBody := func() (io.ReadCloser, error) {
		return io.NopCloser(io.MultiReader(bytes.NewReader(formBytes[:fileStart]),
			io.NewSectionReader(archive, 0, size), bytes.NewReader(formBytes[fileStart:]))), nil
	}
	body, _ := newBody()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+skillPackagesPath, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.ContentLength = int64(len(formBytes)) + size
	request.GetBody = newBody
	c.applyAuthHeaders(ctx, request)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	return parseSkillPackageData[*SkillPackage](response)
}

// DeleteSkillPackage deletes a saved package by stable ID.
func (c *Client) DeleteSkillPackage(ctx context.Context, id string) error {
	response, err := c.doRequest(ctx, http.MethodDelete, skillPackagesPath+"/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return err
	}
	return parseResponse(response, nil)
}

// OpenSkillPackageArchive streams the original ZIP. The caller must close the reader.
func (c *Client) OpenSkillPackageArchive(ctx context.Context, id string) (io.ReadCloser, error) {
	path := skillPackagesPath + "/" + url.PathEscape(id) + "/download"
	response, err := c.doRequestStream(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, parseResponse(response, nil)
	}
	return response.Body, nil
}

func requestSkillPackage[T any](ctx context.Context, client *Client, method, path string, body any, query url.Values) (T, error) {
	response, err := client.doRequest(ctx, method, path, body, query)
	if err != nil {
		var zero T
		return zero, err
	}
	return parseSkillPackageData[T](response)
}

func parseSkillPackageData[T any](response *http.Response) (T, error) {
	var result struct {
		Data *T `json:"data"`
	}
	var zero T
	if err := parseResponse(response, &result); err != nil {
		return zero, err
	}
	if result.Data == nil {
		return zero, fmt.Errorf("skill package response is missing data")
	}
	return *result.Data, nil
}
