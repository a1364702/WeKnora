//go:build cgo

package desktopdevice

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func testAtomicFolderProject(t *testing.T, db *gorm.DB, credential, deviceID string) {
	t.Helper()
	router := gin.New()
	router.POST("/devices/folder-projects", NewHandler(db).CreateFolderProject)
	projectID, bindingID := uuid.NewString(), uuid.NewString()
	create := func(authorization, project, binding string, status int) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"project_id": project, "binding_id": binding, "name": " Folder "})
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "/devices/folder-projects", strings.NewReader(string(body)))
		request.Header.Set("Authorization", "Bearer "+authorization)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		require.Equal(t, status, response.Code, response.Body.String())
		if status == http.StatusCreated || status == http.StatusOK {
			require.JSONEq(t, `{"success":true,"data":{"project_id":"`+project+`","binding_id":"`+binding+`"}}`, response.Body.String())
		}
	}
	create("alice-web", projectID, bindingID, http.StatusUnauthorized)
	create(credential, projectID, bindingID, http.StatusCreated)
	create(credential, projectID, bindingID, http.StatusOK)
	create(credential, projectID, uuid.NewString(), http.StatusConflict)
	conflictingProject := uuid.NewString()
	create(credential, conflictingProject, bindingID, http.StatusConflict)
	var count int64
	require.NoError(t, db.Table("projects").Where("id = ?", conflictingProject).Count(&count).Error)
	require.Zero(t, count, "binding conflict must roll back project creation")
	require.NoError(t, db.Table("local_project_bindings").Where("id = ? AND project_id = ? AND device_id = ? AND native_authorized", bindingID, projectID, deviceID).Count(&count).Error)
	require.EqualValues(t, 1, count)
}
