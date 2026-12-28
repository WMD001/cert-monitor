package lib

import (
	"strings"
	"time"
)

// FormatLocalDateTime 把 ISO 时间串格式化为本地时区的 YYYY-MM-DD HH:mm:ss。
//
// 通知消息给人看，用本地时间比 ISO 串更直观。
// 入参为空或无法解析时返回占位符「—」。
func FormatLocalDateTime(iso string) string {
	if strings.TrimSpace(iso) == "" {
		return "—"
	}
	date, err := ParseISO(iso)
	if err != nil {
		return "—"
	}
	return date.Local().Format("2006-01-02 15:04:05")
}

// ParseISO 解析 ISO 8601 时间串。
//
// 库内写入的时间一律来自 time.Time.Format(time.RFC3339Nano)，
// 但前端与导入文件里可能带毫秒、也可能带时区偏移，这里做几种常见写法的兼容。
func ParseISO(value string) (time.Time, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return time.Time{}, &parseError{value: value}
	}

	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, &parseError{value: value}
}

// parseError 时间解析失败。
type parseError struct {
	value string
}

func (e *parseError) Error() string {
	return "无法解析时间：" + e.value
}
