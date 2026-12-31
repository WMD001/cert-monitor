// Package logging 提供带级别的日志输出。
//
// 级别语义与 pino 一致（TypeScript 版后端用的就是 pino）：
// trace < debug < info < warn < error < fatal < silent。
// 低于当前级别的日志会被直接丢弃，因此 mon_log_level 能真正控制日志量。
//
// 控制台输出流向：debug / info 走 stdout，warn / error / fatal 走 stderr，
// 守护脚本会把两者分别落到 server-YYYY-MM-DD.log 与 server-error-YYYY-MM-DD.log。
// 配置了 mon_log_file（默认开启）时，所有级别的日志会同时写入该文件并按大小轮转。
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
	mu         sync.RWMutex
	level      = LevelInfo
	stdout     = log.New(os.Stdout, "", log.LstdFlags)
	stderr     = log.New(os.Stderr, "", log.LstdFlags)
	fileLogger *log.Logger
	fileWriter *rotatingFileWriter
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

// SetOutputs 替换控制台输出目标，主要给测试用。
func SetOutputs(out, errOut io.Writer) {
	mu.Lock()
	defer mu.Unlock()
	stdout = log.New(out, "", log.LstdFlags)
	stderr = log.New(errOut, "", log.LstdFlags)
}

// InitFile 启用运行日志文件输出。
//
// path 为空表示不写文件；maxBytes <= 0 时按 10MB 处理；maxBackups < 0 视为 0。
// 同一文件路径重复初始化时会先关闭旧句柄，避免文件占用（Windows 上尤其明显）。
func InitFile(path string, maxBytes int64, maxBackups int) error {
	path = strings.TrimSpace(path)
	if path == "" {
		CloseFile()
		return nil
	}
	if maxBytes <= 0 {
		maxBytes = 10 * 1024 * 1024
	}
	if maxBackups < 0 {
		maxBackups = 0
	}

	writer, err := newRotatingFileWriter(path, maxBytes, maxBackups)
	if err != nil {
		return err
	}

	mu.Lock()
	old := fileWriter
	fileWriter = writer
	fileLogger = log.New(writer, "", log.LstdFlags)
	mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	return nil
}

// CloseFile 关闭并停用日志文件输出。
func CloseFile() {
	mu.Lock()
	old := fileWriter
	fileWriter = nil
	fileLogger = nil
	mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

// logf 统一输出：按级别选控制台流向，并同步写入日志文件。
func logf(l Level, format string, args ...any) {
	mu.RLock()
	if l < level {
		mu.RUnlock()
		return
	}
	target := stdout
	if l >= LevelWarn {
		target = stderr
	}
	file := fileLogger
	mu.RUnlock()

	message := fmt.Sprintf("["+l.String()+"] "+format, args...)
	target.Print(message)
	if file != nil {
		file.Print(message)
	}
}

// Tracef 记录 trace 级别日志。
func Tracef(format string, args ...any) {
	logf(LevelTrace, format, args...)
}

// Debugf 记录 debug 级别日志。
func Debugf(format string, args ...any) {
	logf(LevelDebug, format, args...)
}

// Infof 记录 info 级别日志。
func Infof(format string, args ...any) {
	logf(LevelInfo, format, args...)
}

// Warnf 记录 warn 级别日志。
func Warnf(format string, args ...any) {
	logf(LevelWarn, format, args...)
}

// Errorf 记录 error 级别日志。
func Errorf(format string, args ...any) {
	logf(LevelError, format, args...)
}

// Fatalf 记录 fatal 级别日志并退出进程。
//
// 无论当前日志级别如何，fatal 级别一定会输出到控制台与日志文件。
func Fatalf(format string, args ...any) {
	mu.RLock()
	target := stderr
	file := fileLogger
	mu.RUnlock()

	message := fmt.Sprintf("[FATAL] "+format, args...)
	target.Print(message)
	if file != nil {
		file.Print(message)
	}
	os.Exit(1)
}

// Sprint 供需要自行拼装消息的场景使用。
func Sprint(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}
