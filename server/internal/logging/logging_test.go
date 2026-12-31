package logging

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestParseLevel 覆盖各级别字符串与无法识别时的回退。
func TestParseLevel(t *testing.T) {
	cases := map[string]Level{
		"trace":   LevelTrace,
		"debug":   LevelDebug,
		"info":    LevelInfo,
		"INFO":    LevelInfo,
		" warn ":  LevelWarn,
		"warning": LevelWarn,
		"error":   LevelError,
		"fatal":   LevelFatal,
		"silent":  LevelSilent,
		"off":     LevelSilent,
		"none":    LevelSilent,
		"":        LevelInfo,
		"unknown": LevelInfo,
	}

	for input, want := range cases {
		if got := ParseLevel(input); got != want {
			t.Errorf("ParseLevel(%q) = %v，期望 %v", input, got, want)
		}
	}
}

// TestLevelGating 低级别日志应被丢弃，高级别应保留。
func TestLevelGating(t *testing.T) {
	var out, errOut bytes.Buffer
	SetOutputs(&out, &errOut)
	t.Cleanup(func() { SetOutputs(&out, &errOut) })

	original := GetLevel()
	t.Cleanup(func() { SetLevel(original) })

	SetLevel(LevelWarn)
	Infof("这条 info 不该出现")
	Debugf("这条 debug 不该出现")
	Warnf("这条 warn 应该出现")
	Errorf("这条 error 应该出现")

	stdoutText := out.String()
	stderrText := errOut.String()

	if strings.Contains(stdoutText, "不该出现") {
		t.Errorf("info/debug 被丢弃失败，stdout：%q", stdoutText)
	}
	if !strings.Contains(stderrText, "这条 warn 应该出现") {
		t.Errorf("warn 没有输出到 stderr，实际：%q", stderrText)
	}
	if !strings.Contains(stderrText, "这条 error 应该出现") {
		t.Errorf("error 没有输出到 stderr，实际：%q", stderrText)
	}
}

// TestInfoToStdout info 级别走 stdout。
func TestInfoToStdout(t *testing.T) {
	var out, errOut bytes.Buffer
	SetOutputs(&out, &errOut)
	t.Cleanup(func() { SetOutputs(&out, &errOut) })

	original := GetLevel()
	t.Cleanup(func() { SetLevel(original) })

	SetLevel(LevelInfo)
	Infof("启动完成")

	if !strings.Contains(out.String(), "启动完成") {
		t.Errorf("info 没有输出到 stdout，实际：%q", out.String())
	}
	if errOut.Len() != 0 {
		t.Errorf("info 不该写 stderr，实际：%q", errOut.String())
	}
}

// TestLevelOrder 级别顺序：数字越大越严重。
func TestLevelOrder(t *testing.T) {
	if !(LevelTrace < LevelDebug && LevelDebug < LevelInfo &&
		LevelInfo < LevelWarn && LevelWarn < LevelError && LevelError < LevelFatal) {
		t.Error("日志级别顺序不符合预期")
	}
	if LevelSilent <= LevelFatal {
		t.Error("silent 应当高于 fatal")
	}
}

// TestFileOutput 日志文件同时记录各级别，并受日志级别过滤。
func TestFileOutput(t *testing.T) {
	var out, errOut bytes.Buffer
	SetOutputs(&out, &errOut)
	original := GetLevel()
	t.Cleanup(func() {
		SetOutputs(&out, &errOut)
		SetLevel(original)
		CloseFile()
	})

	path := filepath.Join(t.TempDir(), "logs", "cert-monitor.log")
	SetLevel(LevelInfo)
	if err := InitFile(path, 1024*1024, 2); err != nil {
		t.Fatalf("初始化日志文件失败：%v", err)
	}
	Debugf("debug 不该写入")
	Infof("信息日志")
	Warnf("警告日志")

	CloseFile()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取日志文件失败：%v", err)
	}
	content := string(data)
	if !strings.Contains(content, "[INFO] 信息日志") {
		t.Errorf("日志文件缺少 info 日志：%q", content)
	}
	if !strings.Contains(content, "[WARN] 警告日志") {
		t.Errorf("日志文件缺少 warn 日志：%q", content)
	}
	if strings.Contains(content, "debug 不该写入") {
		t.Errorf("低于级别的日志不应写入文件：%q", content)
	}
}

// TestFileRotation 文件超过上限后轮转，并只保留指定份数的历史。
func TestFileRotation(t *testing.T) {
	original := GetLevel()
	t.Cleanup(func() {
		SetLevel(original)
		CloseFile()
	})
	SetLevel(LevelInfo)
	SetOutputs(io.Discard, io.Discard)

	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := InitFile(path, 120, 2); err != nil {
		t.Fatalf("初始化日志文件失败：%v", err)
	}
	for i := 0; i < 12; i++ {
		Infof("轮转测试日志第 %02d 行，补充一些内容让文件尽快超过阈值", i)
	}
	CloseFile()

	for _, name := range []string{"app.log", "app.log.1", "app.log.2"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("期望存在日志文件 %s：%v", name, err)
			continue
		}
		if info.Size() > 200 {
			t.Errorf("日志文件 %s 大小 = %d，轮转未生效", name, info.Size())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "app.log.3")); !os.IsNotExist(err) {
		t.Errorf("超过 maxBackups 的备份不应存在：%v", err)
	}
}

// TestInitFileEmptyPath 空路径表示关闭文件输出。
func TestInitFileEmptyPath(t *testing.T) {
	original := GetLevel()
	t.Cleanup(func() { SetLevel(original) })
	SetLevel(LevelInfo)
	SetOutputs(io.Discard, io.Discard)
	if err := InitFile("", 0, 0); err != nil {
		t.Fatalf("空路径不应报错：%v", err)
	}
	Infof("仅控制台输出")
	CloseFile()
}
