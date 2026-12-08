//go:build !bindings

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// runDesktopPairing 从本机控制台读取配对码。进程退出后不保存设备凭据。
func runDesktopPairing(target *url.URL, projectID string) error {
	if projectID != "" && !localProjectReadsAvailable {
		return errors.New("本地项目只读任务仅支持 Windows 本地 NTFS")
	}
	input, output, err := openDeviceTerminal()
	if err != nil {
		return errors.New("无法使用本机控制台，请从终端启动设备配对")
	}
	defer input.Close()
	if output != input {
		defer output.Close()
	}
	var project *desktopLocalProject
	if projectID != "" {
		reader, closeRoot, err := confirmDesktopProject(input, output, target.Host, projectID)
		if err != nil || reader == nil {
			return err
		}
		defer closeRoot()
		project = &desktopLocalProject{id: projectID, read: reader}
	}

	restore, err := hideDeviceInput(input)
	if err != nil {
		return errors.New("无法隐藏配对码输入")
	}
	fmt.Fprint(output, "请输入配对码（不回显，Ctrl+C 取消）：")
	code, err := readDeviceCode(input)
	restore()
	fmt.Fprintln(output)
	if err != nil {
		fmt.Fprintln(output, err)
		return err
	}
	if code == "" {
		return nil
	}

	name, _ := os.Hostname()
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 100 || strings.ContainsFunc(name, unicode.IsControl) {
		name = "WeKnora Desktop"
	}
	ctx, stop := deviceExitContext()
	defer stop()
	client := newDeviceHTTPClient()
	defer client.CloseIdleConnections()
	err = keepDesktopDeviceOnline(ctx, client, target, code, name, output, 30*time.Second, 5*time.Second, project)
	if err != nil {
		fmt.Fprintln(output, err)
		return err
	}
	fmt.Fprintln(output, "已退出。服务器将在最后一次心跳约 90 秒后将此设备标为离线。")
	return nil
}

// readDeviceCode 在关闭终端回显后读取一行，支持退格和 Ctrl+C。
func readDeviceCode(input io.Reader) (string, error) {
	code, err := readDeviceLine(bufio.NewReader(input), 64)
	if err != nil || code == "" {
		return code, err
	}
	if len(strings.TrimSpace(code)) != 32 {
		return "", errors.New("请输入网页给出的 32 位配对码")
	}
	return strings.TrimSpace(code), nil
}

func readDeviceLine(reader *bufio.Reader, limit int) (string, error) {
	data := make([]byte, 0, limit)
	defer clear(data[:cap(data)])
	for {
		key, err := reader.ReadByte()
		if err != nil {
			return "", errors.New("读取本机输入失败")
		}
		switch key {
		case 3:
			return "", nil
		case '\r', '\n':
			if key == '\r' && reader.Buffered() > 0 {
				if next, _ := reader.Peek(1); next[0] == '\n' {
					_, _ = reader.Discard(1)
				}
			}
			return string(data), nil
		case '\b', 127:
			if len(data) > 0 {
				_, size := utf8.DecodeLastRune(data)
				data = data[:len(data)-size]
			}
		default:
			if len(data) == limit {
				return "", errors.New("本机输入过长")
			}
			data = append(data, key)
		}
	}
}

func newDeviceHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
		// 不让配对码或凭据跟随任何重定向，包括同站点跳转。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// keepDesktopDeviceOnline 先核销一次性配对码，再用本进程内的设备凭据发送心跳。
func keepDesktopDeviceOnline(ctx context.Context, client *http.Client, target *url.URL, code, name string, output io.Writer, interval, retry time.Duration, project *desktopLocalProject) error {
	ctx, cancel := context.WithCancel(ctx)
	var projectDone chan struct{}
	defer func() {
		cancel()
		if projectDone != nil {
			<-projectDone
		}
	}()
	deviceURL := target.JoinPath("api/v1/devices")
	post := func(endpoint, credential string, payload any) (*http.Response, error) {
		// 请求材料和服务端正文不得出现在控制台错误中。
		body, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, deviceURL.JoinPath(endpoint).String(), bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if credential != "" {
			req.Header.Set("Authorization", "Bearer "+credential)
		}
		return client.Do(req)
	}

	response, err := post("pair", "", map[string]string{"code": code, "name": name})
	code = ""
	if ctx.Err() != nil {
		if response != nil {
			_ = response.Body.Close()
		}
		return nil
	}
	if err != nil {
		return errors.New("配对请求失败，请检查服务器地址、证书和网络后获取新配对码")
	}
	if response.StatusCode != http.StatusCreated {
		_ = response.Body.Close()
		if response.StatusCode == http.StatusUnauthorized {
			return errors.New("配对码无效、已过期或已使用，请在网页获取新码")
		}
		return fmt.Errorf("服务器拒绝配对（HTTP %d）", response.StatusCode)
	}
	var pairing struct {
		Success bool `json:"success"` // 服务端是否确认配对成功。
		Data    struct {
			Credential string `json:"credential"` // 仅供当前进程发心跳的设备凭据。
		} `json:"data"` // 配对响应内容。
	}
	err = json.NewDecoder(io.LimitReader(response.Body, 16<<10)).Decode(&pairing)
	_ = response.Body.Close()
	credential := pairing.Data.Credential
	if err != nil || !pairing.Success || credential == "" || strings.ContainsFunc(credential, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return errors.New("服务器未返回有效设备凭据，请获取新配对码后重试")
	}

	fmt.Fprintln(output, "已配对，正在连接。保持此窗口打开，按 Ctrl+C 可退出。")
	var sequence int64 = 1
	connected, interrupted := false, false
	for ctx.Err() == nil {
		response, err := post("heartbeat", credential, map[string]int64{"sequence": sequence})
		delay := retry
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return nil
			}
			if !interrupted {
				fmt.Fprintln(output, "连接中断，正在等网络恢复并重试。")
				interrupted = true
			}
		default:
			status := response.StatusCode
			var conflict struct {
				Data struct {
					LastSequence int64 `json:"last_sequence"` // 服务器已接受的最高序号。
				} `json:"data"` // 心跳冲突时返回的内容。
			}
			if status == http.StatusConflict {
				err = json.NewDecoder(io.LimitReader(response.Body, 4<<10)).Decode(&conflict)
			}
			_ = response.Body.Close()
			switch {
			case status == http.StatusNoContent:
				if sequence == math.MaxInt64 {
					return errors.New("心跳序号已用完，请重新配对")
				}
				sequence++
				if interrupted {
					fmt.Fprintln(output, "连接已恢复，设备在线。")
				} else if !connected {
					fmt.Fprintln(output, "设备在线。")
				}
				connected, interrupted = true, false
				delay = interval
				if project != nil && projectDone == nil {
					projectDone = make(chan struct{})
					go func() {
						defer close(projectDone)
						project.run(ctx, post, credential, output, retry)
					}()
				}
			case status == http.StatusConflict:
				last := conflict.Data.LastSequence
				if err != nil || last < sequence || last == math.MaxInt64 {
					return errors.New("服务器返回的心跳序号无效，请重新配对")
				}
				sequence = last + 1
			case status == http.StatusUnauthorized:
				return errors.New("设备凭据已失效或被撤销，请重新配对")
			case status == http.StatusTooManyRequests || status >= 500:
				if !interrupted {
					fmt.Fprintln(output, "服务器暂不可用，正在等待重试。")
					interrupted = true
				}
			default:
				return fmt.Errorf("服务器拒绝心跳（HTTP %d）", status)
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
	return nil
}
