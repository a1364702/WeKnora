//go:build !bindings

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLocalProjectRetriesResultWithoutReopening(t *testing.T) {
	const projectID = "13592a10-acd8-442a-a7db-292b8b790c36"
	const safeJob = "100edc07-557c-4913-ae9c-62d033574fd9"
	const rejectedJob = "ba401d75-643d-4c44-9acd-78135e1cf150"
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	reads, claims, uploads := 0, 0, 0
	project := desktopLocalProject{id: projectID, read: func(path string) (string, bool) {
		reads++
		if path != "notes.txt" {
			t.Fatalf("读取未经许可的路径 %q", path)
		}
		return "safe text", true
	}}
	project.run(ctx, func(endpoint, credential string, payload any) (*http.Response, error) {
		if credential != testDeviceCredential {
			t.Fatal("未使用本机内存设备凭据")
		}
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		status, body := http.StatusNoContent, ""
		switch endpoint {
		case "project-bindings":
			if string(data) != `{"project_id":"`+projectID+`"}` {
				t.Fatal("绑定请求包含多余数据")
			}
		case "project-jobs/claim":
			claims++
			if string(data) != "{}" {
				t.Fatal("认领请求包含多余数据")
			}
			status = http.StatusOK
			switch claims {
			case 1, 2:
				body = `{"data":{"id":"` + safeJob + `","project_id":"` + projectID + `","path":"notes.txt"}}`
			case 3:
				body = `{"data":{"id":"` + rejectedJob + `","project_id":"other","path":"notes.txt"}}`
			default:
				body = `{"data":{"id":"../escape","project_id":"` + projectID + `","path":"notes.txt"}}`
			}
		case "project-jobs/" + safeJob + "/result":
			uploads++
			if string(data) != `{"status":"completed","content":"safe text"}` {
				t.Fatal("重试更改了内存结果")
			}
			if uploads == 1 {
				status = http.StatusServiceUnavailable
			}
		case "project-jobs/" + rejectedJob + "/result":
			if string(data) != `{"status":"failed"}` {
				t.Fatal("失败结果泄露了信息")
			}
		default:
			t.Fatalf("意外的设备请求地址 %q", endpoint)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	}, testDeviceCredential, io.Discard, time.Millisecond)
	if reads != 1 || claims != 4 || uploads != 2 {
		t.Fatalf("reads=%d claims=%d uploads=%d", reads, claims, uploads)
	}
}
