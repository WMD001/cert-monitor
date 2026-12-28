package store

import (
	"database/sql"
	"strings"

	"github.com/WMD001/cert-monitor/server/internal/domain"
)

// 空值辅助：SQL 里的 NULL 在 Go 侧统一映射成 nil 指针，
// 这样序列化出来的 JSON 就是显式的 null，而不是被悄悄省略。

func nullString(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	text := value.String
	return &text
}

func nullInt(value sql.NullInt64) *int {
	if !value.Valid {
		return nil
	}
	number := int(value.Int64)
	return &number
}

func nullFloat(value sql.NullFloat64) *float64 {
	if !value.Valid {
		return nil
	}
	number := value.Float64
	return &number
}

func nullStatus(value sql.NullString) *domain.MonitorStatus {
	if !value.Valid {
		return nil
	}
	status := domain.MonitorStatus(value.String)
	return &status
}

func nullSeverity(value sql.NullString) *domain.Severity {
	if !value.Valid {
		return nil
	}
	severity := domain.Severity(value.String)
	return &severity
}

func nullEventType(value sql.NullString) *domain.EventType {
	if !value.Valid {
		return nil
	}
	eventType := domain.EventType(value.String)
	return &eventType
}

// OptionalString 区分「字段没传」与「字段显式置空」。
//
// PATCH 接口里 sni / resolve_ip / threshold_days / next_check_at 都允许传 null，
// 而「没传」是要保留原值的，两者语义不同，必须分开表达。
type OptionalString struct {
	// Set 表示本次请求里是否提到了这个字段
	Set bool
	// Value 是字段的新值，nil 表示置空
	Value *string
}

// OptionalInt 同 OptionalString。
type OptionalInt struct {
	Set   bool
	Value *int
}

// OptionalFloat64 同 OptionalString。
type OptionalFloat64 struct {
	Set   bool
	Value *float64
}

// statusArg 把可空的状态转成能直接传给 database/sql 的值。
//
// 自定义的字符串类型指针不是 driver 认识的类型，必须显式转成 string 或 nil。
func statusArg(value *domain.MonitorStatus) any {
	if value == nil {
		return nil
	}
	return string(*value)
}

// severityArg 把可空的严重级别转成能直接传给 database/sql 的值。
func severityArg(value *domain.Severity) any {
	if value == nil {
		return nil
	}
	return string(*value)
}

// joinConditions 把过滤条件拼成 WHERE 子句。
func joinConditions(conditions []string) string {
	return strings.Join(conditions, " AND ")
}
