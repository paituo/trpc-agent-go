//
// Tencent is pleased to support the open source community by making trpc-agent-go available.
//
// Copyright (C) 2025 Tencent.  All rights reserved.
//
// trpc-agent-go is licensed under the Apache License Version 2.0.
//

package log

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// TestConsoleGateSuppressesConsoleSink 验证门控器本身：关闭时 core 不编码不写出，
// 开启时沿用 consoleZapLevel 的级别语义。
func TestConsoleGateSuppressesConsoleSink(t *testing.T) {
	var buf bytes.Buffer
	core := zapcore.NewCore(
		zapcore.NewConsoleEncoder(encoderConfig),
		zapcore.AddSync(&buf),
		consoleOut,
	)
	logger := zap.New(core).Sugar()

	prev := SetConsoleEnabled(false)
	if ConsoleEnabled() {
		t.Fatal("ConsoleEnabled() should be false after SetConsoleEnabled(false)")
	}
	logger.Infof("hidden-%d", 1)
	if buf.Len() != 0 {
		t.Fatalf("console gate closed but sink received %q", buf.String())
	}

	if SetConsoleEnabled(true) {
		t.Fatal("SetConsoleEnabled(true) should report previous state false")
	}
	logger.Infof("visible-%d", 1)
	if !strings.Contains(buf.String(), "visible-1") {
		t.Fatalf("console gate open but sink missing message: %q", buf.String())
	}

	SetConsoleEnabled(prev)
}

// TestConsoleDisabledByProcessReadsEnv 验证判定源只认 env，且取值集合固定。
func TestConsoleDisabledByProcessReadsEnv(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"", false},
		{"on", false},
		{"OFF", true},
		{"false", true},
		{"0", true},
		{"none", true},
		{"  off  ", true},
	}
	for _, c := range cases {
		t.Setenv(EnvLogConsole, c.raw)
		if got := consoleDisabledByProcess(); got != c.want {
			t.Errorf("consoleDisabledByProcess(%q) = %v, want %v", c.raw, got, c.want)
		}
	}
}

// TestAddFileOutputStillWritesWhenGateClosed 验证门控器选型的核心假设：
// AddFileOutput 用 NewTee(现有 core, fileCore) 【替换】Default 之后，console 侧
// 仍受同一个 gate 指针控制，文件侧照常落盘——因此 AddFileOutput 无需任何改动。
func TestAddFileOutputStillWritesWhenGateClosed(t *testing.T) {
	origDefault, origContextDefault := Default, ContextDefault
	origFileAdded := fileCoreAdded

	prev := SetConsoleEnabled(false)
	t.Cleanup(func() { SetConsoleEnabled(prev) })

	dir := t.TempDir()
	// 必须在 TempDir 之后注册：cleanup 是 LIFO，先关文件句柄再删目录
	// （Windows 上句柄未关时 RemoveAll 会失败）。
	t.Cleanup(func() {
		CloseFileOutput()
		Default, ContextDefault = origDefault, origContextDefault
		fileCoreAdded = origFileAdded
	})
	if err := AddFileOutput(dir); err != nil {
		t.Fatalf("AddFileOutput: %v", err)
	}
	if _, ok := Default.(*zap.SugaredLogger); !ok {
		t.Fatal("Default should stay a *zap.SugaredLogger after AddFileOutput")
	}

	const marker = "gate-file-only-marker"
	if err := flushLogFile(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	Infof("%s", marker)
	if err := flushLogFile(); err != nil {
		t.Fatalf("flush after write: %v", err)
	}

	logPath := findLogFile(t, dir)
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !strings.Contains(string(data), marker) {
		t.Fatalf("file sink missing marker while console gate closed: %q", string(data))
	}
}

// TestConsoleGateBlocksInitTimeOutput 端到端验证 env 门控在包初始化阶段生效：
// 即便调用方 main 还没开始解析参数，控制台输出也已被关闭。
//
// 实现方式：以子进程方式重跑本测试二进制，由子进程在日志包初始化完成后立即 Infof，
// 父进程检查子进程 stdout。
func TestConsoleGateBlocksInitTimeOutput(t *testing.T) {
	off := runGateChild(t, EnvLogConsole+"=off")
	if strings.Contains(off, gateChildMarker) {
		t.Fatalf("env=%s 时子进程 stdout 仍出现日志行：\n%s", "off", off)
	}

	// 对照组：同一子进程在不设 env 时必须真的能输出，否则上面的断言无意义。
	on := runGateChild(t, EnvLogConsole+"=on")
	if !strings.Contains(on, gateChildMarker) {
		t.Fatalf("对照组（env=on）子进程 stdout 缺少日志行，用例失效：\n%s", on)
	}
}

const gateChildMarker = "console-gate-child-line"

// TestConsoleGateChild 是 TestConsoleGateBlocksInitTimeOutput 的子进程载荷。
func TestConsoleGateChild(t *testing.T) {
	if os.Getenv("GO_LOG_GATE_CHILD") != "1" {
		t.Skip("helper process for TestConsoleGateBlocksInitTimeOutput")
	}
	Infof("%s", gateChildMarker)
}

func runGateChild(t *testing.T, envKV string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestConsoleGateChild$")
	env := make([]string, 0, len(os.Environ())+2)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, EnvLogConsole+"=") || strings.HasPrefix(kv, "GO_LOG_GATE_CHILD=") {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env, "GO_LOG_GATE_CHILD=1", envKV)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("run child (%s): %v\noutput:\n%s", envKV, err, string(out))
	}
	return string(out)
}

// flushLogFile 同步落盘：AddFileOutput 未暴露 file sink 的 WriteSyncer，
// 这里直接对句柄做 Sync，避免读到尚未写入的缓冲。
func flushLogFile() error {
	if logFile == nil {
		return nil
	}
	return logFile.Sync()
}

// findLogFile 在 AddFileOutput 创建的 <dir>/<date>/ 下找到唯一日志文件。
func findLogFile(t *testing.T, dir string) string {
	t.Helper()
	var found []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(path, ".log") {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk log dir: %v", err)
	}
	if len(found) != 1 {
		t.Fatalf("want exactly 1 log file under %s, got %v", dir, found)
	}
	return found[0]
}
