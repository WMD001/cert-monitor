package logging

import (
	"bytes"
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
