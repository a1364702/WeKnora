//go:build !bindings

package main

import (
	"context"
	"os"
	"os/signal"

	"golang.org/x/sys/windows"
)

// openDeviceTerminal 让 Windows 图形版也能弹出本机配对窗口，且不使用重定向的输入输出。
func openDeviceTerminal() (*os.File, *os.File, error) {
	if _, err := windows.GetConsoleCP(); err != nil {
		result, _, allocErr := windows.NewLazySystemDLL("kernel32.dll").NewProc("AllocConsole").Call()
		if result == 0 {
			return nil, nil, allocErr
		}
	}
	input, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, err
	}
	output, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0)
	if err != nil {
		input.Close()
		return nil, nil, err
	}
	return input, output, nil
}

// hideDeviceInput 不回显配对码，并让 Ctrl+C 由读取逻辑处理，以便退出前恢复终端设置。
func hideDeviceInput(input *os.File) (func(), error) {
	handle := windows.Handle(input.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return nil, err
	}
	if err := windows.SetConsoleMode(handle, mode&^(windows.ENABLE_ECHO_INPUT|windows.ENABLE_LINE_INPUT|windows.ENABLE_PROCESSED_INPUT)); err != nil {
		return nil, err
	}
	return func() { _ = windows.SetConsoleMode(handle, mode) }, nil
}

// deviceExitContext 在 AllocConsole 之后重新注册退出回调，取消正在等待的 HTTPS 请求。
func deviceExitContext() (context.Context, func()) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	setHandler := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")
	handler := windows.NewCallback(func(event uintptr) uintptr {
		if event != windows.CTRL_C_EVENT && event != windows.CTRL_BREAK_EVENT {
			return 0
		}
		stop()
		return 1
	})
	registered, _, _ := setHandler.Call(handler, 1)
	return ctx, func() {
		if registered != 0 {
			_, _, _ = setHandler.Call(handler, 0)
		}
		stop()
	}
}
