// Package logging 提供带级别的日志输出。
//
// 级别语义与 pino 一致（TypeScript 版后端用的就是 pino）：
// trace < debug < info < warn < error < fatal < silent。
// 低于当前级别的日志会被直接丢弃，因此 mon_log_level 能真正控制日志量。
//
// 输出流向：debug / info 走 stdout，warn / error / fatal 走 stderr，
// 守护脚本会把两者分别落到 server-YYYY-MM-DD.log 与 server-error-YYYY-MM-DD.log。
package logging

import (
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync"
)

// Level 日志级别。
type Level int

// 日志级别常量。
const (
	LevelTrace Level = iota
	LevelDebug
	LevelInfo
	LevelWarn
	LevelError
	LevelFatal
	LevelSilent
)

// levelNames 级别到名称的映射，用于输出前缀。
var levelNames = map[Level]string{
	LevelTrace: "TRACE",
	LevelDebug: "DEBUG",
	LevelInfo:  "INFO",
	LevelWarn:  "WARN",
	LevelError: "ERROR",
	LevelFatal: "FATAL",
}

// String 返回级别名称。
func (l Level) String() string {
	if name, ok := levelNames[l]; ok {
		return name
	}
	return "INFO"
}

// ParseLevel 解析日志级别字符串，无法识别时回退到 info。
func ParseLevel(raw string) Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "trace":
		return LevelTrace
	case "debug":
		return LevelDebug
	case "info":
		return LevelInfo
	case "warn", "warning":
		return LevelWarn
	case "error":
		return LevelError
	case "fatal":
		return LevelFatal
	case "silent", "off", "none":
		return LevelSilent
	default:
		return LevelInfo
	}
}

var (
	mu     sync.RWMutex
	level  = LevelInfo
	stdout = log.New(os.Stdout, "", log.LstdFlags)
	stderr = log.New(os.Stderr, "", log.LstdFlags)
)

// SetLevel 设置全局日志级别。
func SetLevel(l Level) {
	mu.Lock()
	defer mu.Unlock()
	level = l
}

// GetLevel 返回当前全局日志级别。
func GetLevel() Level {
	mu.RLock()
	defer mu.RUnlock()
	return level
}

// SetOutputs 替换输出目标，主要给测试用。
func SetOutputs(out, errOut io.Writer) {
	mu.Lock()
	defer mu.Unlock()
	stdout = log.New(out, "", log.LstdFlags)
	stderr = log.New(errOut, "", log.LstdFlags)
}

// enabled 判断某级别是否需要输出。
func enabled(l Level) bool {
	mu.RLock()
	defer mu.RUnlock()
	return l >= level
}

// output 按级别选择 stdout 或 stderr。
func output(l Level) *log.Logger {
	mu.RLock()
	defer mu.RUnlock()
	if l >= LevelWarn {
		return stderr
	}
	return stdout
}

// Tracef 记录 trace 级别日志。
func Tracef(format string, args ...any) {
	if !enabled(LevelTrace) {
		return
	}
	output(LevelTrace).Printf("[TRACE] "+format, args...)
}

// Debugf 记录 debug 级别日志。
func Debugf(format string, args ...any) {
	if !enabled(LevelDebug) {
		return
	}
	output(LevelDebug).Printf("[DEBUG] "+format, args...)
}

// Infof 记录 info 级别日志。
func Infof(format string, args ...any) {
	if !enabled(LevelInfo) {
		return
	}
	output(LevelInfo).Printf("[INFO] "+format, args...)
}

// Warnf 记录 warn 级别日志。
func Warnf(format string, args ...any) {
	if !enabled(LevelWarn) {
		return
	}
	output(LevelWarn).Printf("[WARN] "+format, args...)
}

// Errorf 记录 error 级别日志。
func Errorf(format string, args ...any) {
	if !enabled(LevelError) {
		return
	}
	output(LevelError).Printf("[ERROR] "+format, args...)
}

// Fatalf 记录 fatal 级别日志并退出进程。
//
// 无论当前日志级别如何，fatal 级别一定会输出。
func Fatalf(format string, args ...any) {
	stderr.Printf("[FATAL] "+format, args...)
	os.Exit(1)
}

// Sprint 供需要自行拼装消息的场景使用。
func Sprint(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}
