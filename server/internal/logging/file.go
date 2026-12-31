package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// rotatingFileWriter 按文件大小轮转的日志写入器。
//
// 只依赖标准库、不引入第三方日志库；每次 Write 在锁内完成轮转判断与写入，
// 保证并发打日志时不会写串行。当前文件写到 maxBytes 后，
// 旧文件依次改名为 .1、.2 …，超出 maxBackups 的最旧备份直接删除。
type rotatingFileWriter struct {
	mu         sync.Mutex
	path       string
	maxBytes   int64
	maxBackups int
	file       *os.File
	size       int64
}

// newRotatingFileWriter 打开（或创建）日志文件并记录当前大小，便于重启后继续累计。
func newRotatingFileWriter(path string, maxBytes int64, maxBackups int) (*rotatingFileWriter, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return &rotatingFileWriter{
		path:       path,
		maxBytes:   maxBytes,
		maxBackups: maxBackups,
		file:       file,
		size:       info.Size(),
	}, nil
}

// Write 写入一行日志，写入前判断是否需要轮转。
//
// 单条日志本身超过上限时不会拆分：先正常写入新文件，下一次写入再触发轮转，
// 避免出现一条日志被截断成两半的情况。
func (w *rotatingFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return 0, os.ErrClosed
	}
	if w.maxBytes > 0 && w.size > 0 && w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

// rotateLocked 关闭当前文件并完成备份改名，调用方必须持有锁。
func (w *rotatingFileWriter) rotateLocked() error {
	_ = w.file.Close()
	w.file = nil

	if w.maxBackups > 0 {
		oldest := fmt.Sprintf("%s.%d", w.path, w.maxBackups)
		_ = os.Remove(oldest)
		for i := w.maxBackups - 1; i >= 1; i-- {
			src := fmt.Sprintf("%s.%d", w.path, i)
			dst := fmt.Sprintf("%s.%d", w.path, i+1)
			if _, err := os.Stat(src); err == nil {
				// Windows 上 os.Rename 目标已存在会失败，先删掉目标
				_ = os.Remove(dst)
				_ = os.Rename(src, dst)
			}
		}
		_ = os.Remove(w.path + ".1")
		_ = os.Rename(w.path, w.path+".1")
	} else {
		_ = os.Remove(w.path)
	}

	file, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	w.file = file
	w.size = 0
	return nil
}

// Close 关闭底层文件。
func (w *rotatingFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}
