//go:build cgo

package desktopdevice

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func testLocalProjectReads(t *testing.T, db *gorm.DB, dir string) {
	projectMigration, readMigration := "000150_personal_projects", "000153_local_project_reads"
	if dir == "sqlite" {
		projectMigration, readMigration = "000065_personal_projects", "000068_local_project_reads"
	}
	apply := func(filename string) {
		sql, err := os.ReadFile(filepath.Join("..", "..", "migrations", dir, filename+".sql"))
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(sql)).Error)
	}
	require.NoError(t, db.Exec(`CREATE TABLE sessions (id VARCHAR(36) PRIMARY KEY)`).Error)
	apply(projectMigration + ".up")
	apply(readMigration + ".up")
	project, cloud, foreign := uuid.NewString(), uuid.NewString(), uuid.NewString()
	require.NoError(t, db.Exec(`INSERT INTO projects (id, tenant_id, user_id, name, storage_mode)
		VALUES (?, 7, 'alice', 'Project', 'local'), (?, 7, 'alice', 'Cloud', 'cloud'), (?, 8, 'alice', 'Other', 'local')`, project, cloud, foreign).Error)
	newDevice := func(name, user string, tenant uint64) (string, string) {
		id := uuid.NewString()
		secret, err := newSecret(credentialBytes)
		require.NoError(t, err)
		credential := credentialPrefix + secret
		require.NoError(t, db.Exec(`INSERT INTO desktop_devices (id, tenant_id, user_id, name, credential_digest, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`, id, tenant, user, name, secretDigest(credential), time.Now().UTC()).Error)
		return id, credential
	}
	deviceID, device := newDevice("Desktop", "alice", 7)
	_, otherDevice := newDevice("Another", "alice", 7)
	_, foreignDevice := newDevice("Outside", "alice", 8)
	handler := NewHandler(db)
	engine := gin.New()
	engine.POST("/devices/project-bindings", handler.BindProject)
	engine.POST("/devices/project-jobs/claim", handler.ClaimRead)
	engine.POST("/devices/project-jobs/:id/result", handler.FinishRead)
	web := engine.Group("/local-projects/:id", func(c *gin.Context) {
		caller := types.Caller{TenantID: 7, UserID: "alice", Role: types.TenantRoleOwner}
		switch c.GetHeader("Authorization") {
		case "Bearer web":
		case "Bearer bob":
			caller.UserID = "bob"
		case "Bearer other-space":
			caller.TenantID = 8
		default:
			c.AbortWithStatus(401)
			return
		}
		ctx := types.WithCaller(c.Request.Context(), caller)
		ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: caller.UserID})
		ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
		c.Request = c.Request.WithContext(ctx)
	})
	web.GET("/binding", handler.GetProjectBinding)
	web.DELETE("/binding", handler.UnbindProject)
	web.GET("/jobs", handler.ListReads)
	web.POST("/jobs", handler.SubmitRead)
	call := func(method, path, credential, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+credential)
		req.Header.Set("X-Tenant-ID", "8")
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		return response
	}
	expect := func(response *httptest.ResponseRecorder, code int) string {
		t.Helper()
		require.Equal(t, code, response.Code, response.Body.String())
		return response.Body.String()
	}
	bind := func(id, token string) *httptest.ResponseRecorder {
		return call("POST", "/devices/project-bindings", token, `{"project_id":"`+id+`"}`)
	}
	const claimPath = "/devices/project-jobs/claim"
	claim := func(token string) *httptest.ResponseRecorder { return call("POST", claimPath, token, `{}`) }
	finish := func(id, token, body string) *httptest.ResponseRecorder {
		return call("POST", "/devices/project-jobs/"+id+"/result", token, body)
	}
	webPath := "/local-projects/" + project
	jobsPath := webPath + "/jobs"
	const request = `{"path":"notes/readme.txt"}`
	decodeJob := func(response *httptest.ResponseRecorder) claimedReadJob {
		var result struct{ Data claimedReadJob }
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
		require.NotEmpty(t, result.Data.ID)
		return result.Data
	}
	queue := func() string {
		response := call("POST", jobsPath, "web", request)
		expect(response, 201)
		return decodeJob(response).ID
	}
	readJobs := func() map[string]projectReadJob {
		response := call("GET", jobsPath, "web", "")
		expect(response, 200)
		require.Equal(t, "private, no-store", response.Header().Get("Cache-Control"))
		var result struct{ Data []projectReadJob }
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
		jobs := make(map[string]projectReadJob, len(result.Data))
		for _, job := range result.Data {
			jobs[job.ID] = job
		}
		return jobs
	}
	require.JSONEq(t, `{"success":true,"data":null}`, expect(call("GET", webPath+"/binding", "web", ""), 200))
	expect(call("POST", jobsPath, "web", request), 409)
	expect(bind(project, "web"), 401)
	expect(bind(project, foreignDevice), 404)
	expect(bind(cloud, device), 404)
	expect(bind(foreign, device), 404)
	expect(bind(project, device), 204)
	expect(bind(project, device), 204)
	expect(bind(project, otherDevice), 409)
	require.JSONEq(t, `{"success":true,"data":{"device_id":"`+deviceID+`","device_name":"Desktop","online":false}}`,
		expect(call("GET", webPath+"/binding", "web", ""), 200))
	for _, token := range []string{"bob", "other-space"} {
		expect(call("GET", jobsPath, token, ""), 404)
		expect(call("DELETE", webPath+"/binding", token, ""), 404)
	}
	expect(call("POST", jobsPath, device, request), 401)
	expect(call("POST", claimPath, device, `null`), 400)
	expect(call("POST", claimPath, device, `{"project_id":"wrong"}`), 400)
	for _, path := range []string{"/tmp/file", `C:\Users\name`, `notes\file`, "notes/../secret", "notes//file", "./notes", "NUL.txt", "a/COM1.ini", "a/file:stream"} {
		body, err := json.Marshal(map[string]string{"path": path})
		require.NoError(t, err)
		expect(call("POST", jobsPath, "web", string(body)), 400)
	}

	job := queue() // 离线设备依然可排队。
	expect(claim(otherDevice), 204)
	claims := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { claims <- claim(device) }()
	}
	accepted, empty := <-claims, <-claims
	if accepted.Code == 204 {
		accepted, empty = empty, accepted
	}
	expect(accepted, 200)
	expect(empty, 204)
	require.Equal(t, claimedReadJob{ID: job, ProjectID: project, Path: "notes/readme.txt"}, decodeJob(accepted))
	expect(finish(job, otherDevice, `{"status":"completed","content":"wrong"}`), 404)
	expect(finish(job, device, `{"status":"completed","content":"`+strings.Repeat("x", maxReadContentBytes+1)+`"}`), 400)
	expect(finish(job, device, "{\"status\":\"completed\",\"content\":\"\xff\"}"), 400)
	expect(finish(job, device, `{"status":"completed","content":"`+strings.Repeat("x", maxReadContentBytes)+`"}`), 204)
	expect(finish(job, device, `{"status":"failed"}`), 404)
	stored := readJobs()[job]
	require.Equal(t, "completed", stored.Status)
	require.Len(t, *stored.Content, maxReadContentBytes)

	failed := queue()
	expect(claim(device), 200)
	expect(finish(failed, device, `{"status":"failed","content":"C:/private/report"}`), 204)
	require.Nil(t, readJobs()[failed].Content)
	running := queue()
	expect(claim(device), 200)
	pending := queue()
	require.NoError(t, db.Exec(`UPDATE local_project_read_jobs SET expires_at = ? WHERE id IN ?`, time.Now().UTC().Add(-time.Second), []string{running, pending}).Error)
	expect(claim(device), 204)
	expect(finish(running, device, `{"status":"completed"}`), 404)
	history := readJobs()
	require.Equal(t, "unknown", history[running].Status)
	require.Equal(t, "canceled", history[pending].Status)

	var queuedIDs []string
	responses := make(chan *httptest.ResponseRecorder, maxActiveReads+2)
	for range cap(responses) {
		go func() { responses <- call("POST", jobsPath, "web", request) }()
	}
	for range cap(responses) {
		response := <-responses
		if response.Code == 201 {
			queuedIDs = append(queuedIDs, decodeJob(response).ID)
		} else {
			expect(response, 409)
		}
	}
	require.Len(t, queuedIDs, maxActiveReads)
	lastClaim := claim(device)
	expect(lastClaim, 200)
	inFlight := decodeJob(lastClaim).ID
	expect(call("DELETE", webPath+"/binding", "web", ""), 204)
	expect(call("POST", jobsPath, "web", request), 409)
	expect(bind(project, device), 204)
	expect(claim(device), 204)
	expect(finish(inFlight, device, `{"status":"completed","content":"late"}`), 404)
	require.Equal(t, "unknown", readJobs()[inFlight].Status)

	late := queue()
	expect(claim(device), 200)
	ctx := types.WithCaller(t.Context(), types.Caller{UserID: "alice", TenantID: 7})
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "alice"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	require.NoError(t, handler.devices.revoke(ctx, deviceID))
	expect(claim(device), 401)
	expect(finish(late, device, `{"status":"completed"}`), 401)
	expect(call("POST", jobsPath, "web", request), 409)
	expect(call("DELETE", webPath+"/binding", "web", ""), 204)
	expect(bind(project, otherDevice), 204)
	expect(claim(otherDevice), 204)
	require.Equal(t, "unknown", readJobs()[late].Status)
	apply(readMigration + ".down")
	require.False(t, db.Migrator().HasTable("local_project_read_jobs"))
	require.False(t, db.Migrator().HasTable("local_project_bindings"))
	require.True(t, db.Migrator().HasTable("projects"))
}
