//go:build cgo

package desktopdevice

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupProjectReads(t *testing.T, db *gorm.DB, dir string) (string, string) {
	t.Helper()
	projectMigration, readMigration, scopedMigration := "000150_personal_projects", "000153_local_project_reads", "000154_scoped_local_project_jobs"
	if dir == "sqlite" {
		projectMigration, readMigration, scopedMigration = "000065_personal_projects", "000068_local_project_reads", "000069_scoped_local_project_jobs"
	}
	require.NoError(t, db.Exec(`CREATE TABLE sessions (
		id VARCHAR(36) PRIMARY KEY, tenant_id BIGINT, user_id VARCHAR(512), kind VARCHAR(32) NOT NULL DEFAULT '',
		owner_auth_source VARCHAR(32) NOT NULL DEFAULT 'web', description TEXT, deleted_at TIMESTAMP
	)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE im_channel_sessions (session_id VARCHAR(36) NOT NULL)`).Error)
	testMigration(t, db, dir, projectMigration+".up")
	testMigration(t, db, dir, readMigration+".up")
	testMigration(t, db, dir, scopedMigration+".up")
	return readMigration, scopedMigration
}

func testLocalProjectReads(t *testing.T, db *gorm.DB, dir, readMigration, scopedMigration, directoryMigration string) {
	project, cloud, foreignProject := uuid.NewString(), uuid.NewString(), uuid.NewString()
	require.NoError(t, db.Exec(`INSERT INTO projects (id, tenant_id, user_id, name, storage_mode)
		VALUES (?, 7, 'alice', 'Project', 'local'), (?, 7, 'alice', 'Cloud', 'cloud'), (?, 8, 'alice', 'Other', 'local')`, project, cloud, foreignProject).Error)
	handler := NewHandler(db)
	loginContext := func(ctx context.Context, caller types.Caller) context.Context {
		ctx = types.WithCaller(ctx, caller)
		ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: caller.UserID})
		return types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	}
	alice := types.Caller{TenantID: 7, UserID: "alice", Role: types.TenantRoleOwner}
	ctx := loginContext(t.Context(), alice)
	newDevice := func(ctx context.Context, token, name string) (string, string) {
		t.Helper()
		registered, err := handler.devices.register(ctx, token, "", name)
		require.NoError(t, err)
		return registered.Device.ID, registered.Credential
	}
	deviceID, device := newDevice(ctx, "alice-web", "Desktop")
	otherDeviceID, otherDevice := newDevice(ctx, "alice-web", "Another")
	foreign := types.Caller{TenantID: 8, UserID: "alice", Role: types.TenantRoleOwner}
	_, foreignDevice := newDevice(loginContext(t.Context(), foreign), "alice-workspace-8", "Outside")
	engine := gin.New()
	engine.POST("/devices/project-bindings", handler.BindProject)
	engine.POST("/devices/project-jobs/claim", handler.ClaimRead)
	engine.POST("/devices/project-jobs/:id/result", handler.FinishRead)
	engine.POST("/devices/heartbeat", handler.Heartbeat)
	engine.POST("/devices/disconnect", handler.Disconnect)
	web := engine.Group("/local-projects/:id", func(c *gin.Context) {
		caller := alice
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
		c.Request = c.Request.WithContext(loginContext(c.Request.Context(), caller))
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
	bind := func(id, bindingID, token string) *httptest.ResponseRecorder {
		return call("POST", "/devices/project-bindings", token, `{"project_id":"`+id+`","binding_id":"`+bindingID+`"}`)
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
	readJobs := func(sessionID ...string) map[string]projectReadJob {
		path := jobsPath
		if len(sessionID) > 0 {
			path += "?session_id=" + sessionID[0]
		}
		response := call("GET", path, "web", "")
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
	bindingID := uuid.NewString()
	expect(bind(project, bindingID, "web"), 401)
	expect(bind(project, bindingID, foreignDevice), 404)
	expect(bind(cloud, bindingID, device), 404)
	expect(bind(foreignProject, bindingID, device), 404)
	expect(bind(project, bindingID, device), 200)
	expect(bind(project, bindingID, device), 200)
	expect(bind(project, uuid.NewString(), otherDevice), 409)
	legacyJob := uuid.NewString()
	now := time.Now().UTC()
	require.NoError(t, db.Exec(`INSERT INTO local_project_read_jobs (id, project_id, binding_id, path, status, content, created_at, expires_at)
		SELECT ?, project_id, id, 'legacy.txt', 'completed', 'legacy result', ?, ? FROM local_project_bindings WHERE project_id = ?`,
		legacyJob, now, now, project).Error)
	require.Equal(t, operationRead, readJobs()[legacyJob].Operation)
	require.Equal(t, "legacy result", *readJobs()[legacyJob].Content)
	require.JSONEq(t, `{"success":true,"data":{"device_id":"`+deviceID+`","device_name":"Desktop","online":true}}`,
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

	job := queue()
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
	require.Equal(t, claimedReadJob{ID: job, ProjectID: project, BindingID: bindingID, Path: "notes/readme.txt", Operation: operationRead}, decodeJob(accepted))
	expect(finish(job, otherDevice, `{"status":"completed","content":"wrong"}`), 404)
	expect(finish(job, device, `{"status":"completed","content":"`+strings.Repeat("x", maxReadContentBytes+1)+`"}`), 400)
	expect(finish(job, device, "{\"status\":\"completed\",\"content\":\"\xff\"}"), 400)
	expect(finish(job, device, `{"status":"completed","content":"`+strings.Repeat("x", maxReadContentBytes)+`"}`), 204)
	expect(finish(job, device, `{"status":"failed"}`), 404)
	stored := readJobs()[job]
	require.Equal(t, "completed", stored.Status)
	require.Len(t, *stored.Content, maxReadContentBytes)

	session, secondSession := uuid.NewString(), uuid.NewString()
	insertSession := func(id, projectID, user, kind, source string, tenantID int) {
		t.Helper()
		require.NoError(t, db.Exec(`INSERT INTO sessions (id, project_id, user_id, kind, owner_auth_source, tenant_id) VALUES (?, ?, ?, ?, ?, ?)`,
			id, projectID, user, kind, source, tenantID).Error)
	}
	insertSession(session, project, "alice", "", "web", 7)
	insertSession(secondSession, project, "alice", "", "", 7)
	for _, mismatch := range []struct {
		projectID, user, kind, source string
		tenantID                      int
	}{
		{cloud, "alice", "", "web", 7},
		{project, "bob", "", "web", 7},
		{project, "alice", "", "web", 8},
		{project, "alice", types.SessionKindAssistant, "web", 7},
		{project, "alice", "", "api_key", 7},
	} {
		id := uuid.NewString()
		insertSession(id, mismatch.projectID, mismatch.user, mismatch.kind, mismatch.source, mismatch.tenantID)
		expect(call("GET", jobsPath+"?session_id="+id, "web", ""), 404)
		expect(call("POST", jobsPath, "web", `{"path":"notes.txt","session_id":"`+id+`"}`), 404)
	}
	channelSession := uuid.NewString()
	insertSession(channelSession, project, "alice", "", "", 7)
	require.NoError(t, db.Exec(`INSERT INTO im_channel_sessions (session_id) VALUES (?)`, channelSession).Error)
	expect(call("GET", jobsPath+"?session_id="+channelSession, "web", ""), 404)
	for _, query := range []string{"session_id=", "session_id=oops", "session_id=%z", "session_id=" + session + "&session_id=" + secondSession} {
		expect(call("GET", jobsPath+"?"+query, "web", ""), 404)
	}
	for _, value := range []string{`null`, `""`, `"missing"`, `17`} {
		expect(call("POST", jobsPath, "web", `{"path":"notes.txt","session_id":`+value+`}`), 404)
	}
	expect(call("POST", jobsPath, "web", `{"path":"notes.txt","device_id":"`+otherDeviceID+`"}`), 409)
	expect(call("POST", jobsPath, "web", `{"path":".","operation":"read"}`), 400)
	expect(call("POST", jobsPath, "web", `{"path":"../", "operation":"list"}`), 400)
	expect(call("POST", jobsPath, "web", `{"path":"notes.txt","operation":"write"}`), 400)
	expect(call("POST", claimPath, device, `{"operations":["write"]}`), 400)
	queueScoped := func(operation, path, sessionID string) string {
		t.Helper()
		body, err := json.Marshal(map[string]string{"operation": operation, "path": path, "session_id": sessionID, "device_id": deviceID})
		require.NoError(t, err)
		response := call("POST", jobsPath, "web", string(body))
		expect(response, 201)
		return decodeJob(response).ID
	}
	claimList := func(token string) *httptest.ResponseRecorder {
		return call("POST", claimPath, token, `{"operations":["read","list"]}`)
	}
	listed := queueScoped("list", ".", session)
	scopedRead := queueScoped("read", "notes.txt", secondSession)
	var legacyPending []string
	require.NoError(t, db.Raw(`SELECT j.id FROM local_project_read_jobs AS j JOIN local_project_bindings AS b ON b.id = j.binding_id
		WHERE j.status = 'pending' AND j.expires_at > ? AND b.device_id = ?`, time.Now().UTC(), deviceID).Scan(&legacyPending).Error)
	require.Empty(t, legacyPending)
	legacyClaim := claim(device)
	expect(legacyClaim, 200)
	require.Equal(t, scopedRead, decodeJob(legacyClaim).ID)
	expect(claim(device), 204)
	expect(finish(scopedRead, device, `{"status":"completed","entries":[],"truncated":false}`), 400)
	expect(finish(scopedRead, device, `{"status":"completed","content":"session only"}`), 204)
	expect(claimList(otherDevice), 204)
	claimedList := claimList(device)
	expect(claimedList, 200)
	require.Equal(t, claimedReadJob{ID: listed, ProjectID: project, BindingID: bindingID, Path: ".", Operation: operationList}, decodeJob(claimedList))
	for _, malformed := range []string{
		`{"status":"completed","content":"not a list"}`,
		`{"status":"completed","entries":[]}`,
		`{"status":"completed","entries":[{"name":"dir/file","kind":"file"}],"truncated":false}`,
		`{"status":"completed","entries":[{"name":"C:private","kind":"file"}],"truncated":false}`,
		`{"status":"completed","entries":[{"name":"file","kind":"symlink"}],"truncated":false}`,
		`{"status":"completed","entries":[{"name":"file","kind":"file"},{"name":"file","kind":"directory"}],"truncated":false}`,
		`{"status":"completed","entries":[{"name":"` + strings.Repeat("a", 256) + `","kind":"file"}],"truncated":false}`,
		`{"status":"completed","entries":[` + strings.Repeat(`{"name":"file","kind":"file"},`, maxDirectoryEntries) + `{"name":"extra","kind":"file"}],"truncated":true}`,
	} {
		expect(finish(listed, device, malformed), 400)
	}
	expect(finish(listed, device, `{"status":"completed","entries":[{"name":"notes","kind":"directory"},{"name":"report.txt","kind":"file"}],"truncated":true}`), 204)
	history := readJobs(session)
	require.Len(t, history, 1)
	require.Equal(t, session, history[listed].SessionID)
	require.Equal(t, operationList, history[listed].Operation)
	require.Equal(t, []directoryEntry{{Name: "notes", Kind: "directory"}, {Name: "report.txt", Kind: "file"}}, *history[listed].Entries)
	require.True(t, *history[listed].Truncated)
	require.Nil(t, history[listed].Content)
	require.NotContains(t, readJobs(), listed)
	require.NotContains(t, readJobs(), scopedRead)
	require.NotContains(t, readJobs(secondSession), listed)
	require.Equal(t, "session only", *readJobs(secondSession)[scopedRead].Content)
	// 旧二进制仍然按整个项目查询旧表，不能看到任何会话任务或目录结果。
	var legacyIDs []string
	require.NoError(t, db.Raw(`SELECT id FROM local_project_read_jobs WHERE project_id = ?`, project).Scan(&legacyIDs).Error)
	require.ElementsMatch(t, []string{legacyJob, job}, legacyIDs)
	emptyList := queueScoped("list", "notes", secondSession)
	expect(claimList(device), 200)
	expect(finish(emptyList, device, `{"status":"completed","entries":[],"truncated":false}`), 204)
	storedEmptyList := readJobs(secondSession)[emptyList]
	require.Equal(t, []directoryEntry{}, *storedEmptyList.Entries)
	require.False(t, *storedEmptyList.Truncated)

	moved := queueScoped("read", "moving.txt", session)
	expect(claim(device), 200)
	queueScoped("read", "pending.txt", session)
	queueScoped("read", "deleted.txt", secondSession)
	queueScoped("list", ".", secondSession)
	expect(call("POST", jobsPath, "web", request), 409)
	require.NoError(t, db.Exec(`UPDATE sessions SET project_id = ? WHERE id = ?`, cloud, session).Error)
	expect(call("GET", jobsPath+"?session_id="+session, "web", ""), 404)
	expect(finish(moved, device, `{"status":"completed","content":"moved"}`), 404)
	whileMoved := queue() // 已移动会话的 pending 和 running 都不再占用额度。
	require.NoError(t, db.Exec(`UPDATE sessions SET deleted_at = ? WHERE id = ?`, time.Now().UTC(), secondSession).Error)
	expect(call("GET", jobsPath+"?session_id="+secondSession, "web", ""), 404)
	expect(call("POST", jobsPath, "web", `{"path":"notes.txt","session_id":"`+secondSession+`"}`), 404)
	for range maxActiveReads - 1 {
		queue()
	}
	expect(call("POST", jobsPath, "web", request), 409)
	for range maxActiveReads {
		claimed := claimList(device)
		expect(claimed, 200)
		expect(finish(decodeJob(claimed).ID, device, `{"status":"failed"}`), 204)
	}
	require.Equal(t, "failed", readJobs()[whileMoved].Status)
	expect(claimList(device), 204)
	require.NoError(t, db.Exec(`DELETE FROM sessions WHERE id IN ?`, []string{session, secondSession}).Error)
	var scopedCount int64
	require.NoError(t, db.Table("local_project_scoped_jobs").Where("session_id IS NOT NULL").Count(&scopedCount).Error)
	require.Zero(t, scopedCount)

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
	history = readJobs()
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
	expect(bind(project, uuid.NewString(), device), 200)
	expect(claim(device), 204)
	expect(finish(inFlight, device, `{"status":"completed","content":"late"}`), 404)
	require.Equal(t, "unknown", readJobs()[inFlight].Status)

	late := queue()
	expect(claim(device), 200)
	require.NoError(t, handler.devices.revoke(ctx, deviceID))
	expect(claim(device), 401)
	expect(finish(late, device, `{"status":"completed"}`), 401)
	expect(call("POST", jobsPath, "web", request), 409)
	expect(call("DELETE", webPath+"/binding", "web", ""), 204)
	expect(bind(project, uuid.NewString(), otherDevice), 200)
	expect(claim(otherDevice), 204)
	require.Equal(t, "unknown", readJobs()[late].Status)

	leaseProject := uuid.NewString()
	require.NoError(t, db.Exec(`INSERT INTO projects (id, tenant_id, user_id, name, storage_mode)
		VALUES (?, 7, 'alice', 'Registered device project', 'local')`, leaseProject).Error)
	registered, err := handler.devices.register(ctx, "alice-web", "", "Signed-in desktop")
	require.NoError(t, err)
	bindingID = uuid.NewString()
	expect(bind(project, bindingID, otherDevice), 409)
	expect(call("POST", "/devices/project-bindings", registered.Credential, `{"project_id":"`+leaseProject+`"}`), 400)
	require.NoError(t, db.Exec(`INSERT INTO local_project_bindings (id, project_id, device_id, native_authorized)
		VALUES (?, ?, ?, FALSE)`, uuid.NewString(), leaseProject, registered.Device.ID).Error)
	leasePath := "/local-projects/" + leaseProject
	expect(call("POST", leasePath+"/jobs", "web", request), 409)
	for range 2 {
		response := bind(leaseProject, bindingID, registered.Credential)
		require.JSONEq(t, `{"success":true,"data":{"binding_id":"`+bindingID+`"}}`, expect(response, 200))
		require.Equal(t, "private, no-store", response.Header().Get("Cache-Control"))
	}
	expect(bind(leaseProject, uuid.NewString(), registered.Credential), 409)
	leaseJob := call("POST", leasePath+"/jobs", "web", request)
	expect(leaseJob, 201)
	claimResult := claim(registered.Credential)
	expect(claimResult, 200)
	require.Equal(t, bindingID, decodeJob(claimResult).BindingID)
	assertDenied := func(credential string) {
		expect(call("POST", "/devices/heartbeat", credential, `{"sequence":2}`), 401)
		expect(call("POST", "/devices/disconnect", credential, ""), 401)
		expect(bind(leaseProject, bindingID, credential), 401)
		expect(claim(credential), 401)
		expect(finish(decodeJob(leaseJob).ID, credential, `{"status":"completed","content":"late"}`), 401)
	}
	require.NoError(t, db.Exec(`UPDATE users SET is_active = FALSE WHERE id = 'alice'`).Error)
	assertDenied(registered.Credential)
	require.NoError(t, db.Exec(`UPDATE users SET is_active = TRUE WHERE id = 'alice'`).Error)
	require.NoError(t, db.Exec(`UPDATE desktop_devices SET last_seen_at = ? WHERE id = ?`,
		deviceLeaseCutoff(time.Now().UTC()).Add(-time.Second), registered.Device.ID).Error)
	assertDenied(registered.Credential)
	expect(call("POST", leasePath+"/jobs", "web", request), 409)
	resumed, err := handler.devices.register(ctx, "alice-web", registered.Device.ID, "Signed-in desktop")
	require.NoError(t, err)
	assertDenied(registered.Credential)
	// 刷新只撤销旧 refresh 行，已过 JWT 期限的 access 行仍用来观察全账号撤销。
	require.NoError(t, db.Exec(`INSERT INTO auth_tokens (id, user_id, token, token_type, expires_at) VALUES
		('refresh-token', 'alice', 'alice-refresh', 'refresh_token', ?), ('new-token', 'alice', 'alice-new', 'access_token', ?)`,
		time.Now().UTC().Add(time.Hour), time.Now().UTC().Add(time.Hour)).Error)
	require.NoError(t, db.Exec(`UPDATE auth_tokens SET is_revoked = TRUE WHERE id = 'refresh-token'`).Error)
	require.NoError(t, db.Exec(`UPDATE auth_tokens SET expires_at = ? WHERE id = 'alice-token'`, time.Now().UTC().Add(-time.Minute)).Error)
	expect(call("POST", "/devices/heartbeat", resumed.Credential, `{"sequence":1}`), 204)
	absolute, err := handler.devices.register(ctx, "alice-new", registered.Device.ID, "Signed-in desktop")
	require.NoError(t, err)
	require.NoError(t, db.Exec(`UPDATE auth_tokens SET expires_at = ? WHERE id = 'new-token'`,
		time.Now().UTC().Add(-loginTokenGrace-time.Minute)).Error)
	assertDenied(absolute.Credential)
	require.NoError(t, db.Exec(`UPDATE auth_tokens SET expires_at = ? WHERE id = 'new-token'`, time.Now().UTC().Add(time.Hour)).Error)
	// 退出、用户改密及管理员重置都使用相同的全账号撤销路径。
	require.NoError(t, repository.NewAuthTokenRepository(db).RevokeTokensByUserID(ctx, "alice"))
	assertDenied(absolute.Credential)
	expect(call("POST", leasePath+"/jobs", "web", request), 409)
	expect(call("POST", "/devices/heartbeat", otherDevice, `{"sequence":1}`), 401)
	require.NoError(t, db.Exec(`INSERT INTO auth_tokens (id, user_id, token, token_type, expires_at)
		VALUES ('downgrade-token', 'alice', 'alice-signed-back-in', 'access_token', ?)`, time.Now().UTC().Add(time.Hour)).Error)
	_, err = handler.devices.register(ctx, "alice-signed-back-in", otherDeviceID, "Another")
	require.NoError(t, err)

	insertSession(session, project, "alice", "", "web", 7)
	queueScopedBody := `{"path":"downgrade.txt","session_id":"` + session + `"}`
	scopedDowngrade := call("POST", jobsPath, "web", queueScopedBody)
	listDowngrade := call("POST", jobsPath, "web", `{"path":".","operation":"list"}`)
	expect(scopedDowngrade, 201)
	expect(listDowngrade, 201)
	testMigration(t, db, dir, directoryMigration+".down")
	testMigration(t, db, dir, scopedMigration+".down")
	var downgradeCount int64
	require.NoError(t, db.Table("local_project_read_jobs").Where("id IN ?", []string{decodeJob(scopedDowngrade).ID, decodeJob(listDowngrade).ID}).Count(&downgradeCount).Error)
	require.Zero(t, downgradeCount)
	testMigration(t, db, dir, readMigration+".down")
	require.False(t, db.Migrator().HasTable("local_project_read_jobs"))
	require.False(t, db.Migrator().HasTable("local_project_bindings"))
	require.True(t, db.Migrator().HasTable("projects"))
}
