//go:build !bindings && !windows

package main

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
)

// openDeviceTerminal 从控制终端获取输入和输出，避开管道和文件重定向。
func openDeviceTerminal() (*os.File, *os.File, error) {
	terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	return terminal, terminal, err
}

// hideDeviceInput 使用系统 stty 暂时关闭回显和信号转换；配对码从未交给 stty。
func hideDeviceInput(input *os.File) (func(), error) {
	stty, err := exec.LookPath("stty")
	if err != nil {
		return nil, err
	}
	readMode := exec.Command(stty, "-g")
	readMode.Stdin = input
	mode, err := readMode.Output()
	if err != nil {
		return nil, err
	}
	setMode := exec.Command(stty, "-echo", "-icanon", "-isig", "min", "1", "time", "0")
	setMode.Stdin = input
	if err := setMode.Run(); err != nil {
		return nil, err
	}
	return func() {
		restore := exec.Command(stty, strings.TrimSpace(string(mode)))
		restore.Stdin = input
		_ = restore.Run()
	}, nil
}

func deviceExitContext() (context.Context, func()) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}
