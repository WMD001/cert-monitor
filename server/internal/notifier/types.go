// Package notifier 实现各通知渠道的投递适配器：邮件、Webhook、企业微信群机器人。
//
// 与 TypeScript 版（server/src/notifier/）一一对应，
// 各渠道的报文格式与错误文案保持一致，方便两边对照排查。
package notifier

import (
	"encoding/json"
	"strconv"

	"github.com/WMD001/cert-monitor/server/internal/domain"
)

// Payload 通知渠道统一负载，各适配器只负责投递格式。
//
// 可空字段用指针，语义对应 TypeScript 版的 `string | null`：
// nil 表示"没有这个值"，与"有值但内容为空字符串"是两回事。
type Payload struct {
	EventID        int64                // 事件编号
	MonitorID      int64                // 监控目标编号
	MonitorName    string               // 监控名称
	Host           string               // 域名或 IP
	Port           int                  // 端口
	Title          string               // 事件标题
	Message        string               // 检测结论
	Severity       domain.Severity      // 严重级别
	Status         domain.MonitorStatus // 监控状态
	ExpiresAt      *string              // 证书到期时间，nil 表示未知
	DaysRemaining  *float64             // 剩余天数，nil 表示未知
	Fingerprint256 *string              // 证书指纹，nil 表示未知
	OccurredAt     string               // 事件发生时间
}

// optionalString 取指针指向的字符串，nil 时返回空串。
func optionalString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// optionalDays 把剩余天数格式化成字符串，nil 时返回空串。
//
// 用 FormatFloat 而不是转成整数：剩余天数可能是小数（如 0.5 天），
// 直接截断会丢掉精度。
func optionalDays(value *float64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatFloat(*value, 'f', -1, 64)
}

// configString 从渠道配置里取字符串，缺失或类型不对都当作空串。
func configString(raw map[string]any, key string) string {
	value, ok := raw[key].(string)
	if !ok {
		return ""
	}
	return value
}

// configInt 从渠道配置里取整数。
//
// 渠道配置是 JSON 反序列化出来的，数字全是 float64，这里统一转成 int。
// 字段缺失或类型不对时返回 false，由调用方决定默认值。
func configInt(raw map[string]any, key string) (int, bool) {
	switch value := raw[key].(type) {
	case float64:
		return int(value), true
	case float32:
		return int(value), true
	case int:
		return value, true
	case int64:
		return int(value), true
	case json.Number:
		parsed, err := value.Int64()
		if err != nil {
			return 0, false
		}
		return int(parsed), true
	default:
		return 0, false
	}
}

// configBool 从渠道配置里取布尔值，缺失或类型不对时返回 false。
func configBool(raw map[string]any, key string) (bool, bool) {
	value, ok := raw[key].(bool)
	return value, ok
}

// configStringList 从渠道配置里取字符串列表。
//
// 兼容两种来源：JSON 反序列化得到的 []any，
// 以及 Go 代码里直接构造的 []string。
// 数组里混进非字符串时视为配置不合法。
func configStringList(raw map[string]any, key string) ([]string, bool) {
	switch value := raw[key].(type) {
	case []string:
		return value, true
	case []any:
		items := make([]string, 0, len(value))
		for _, item := range value {
			text, ok := item.(string)
			if !ok {
				return nil, false
			}
			items = append(items, text)
		}
		return items, true
	default:
		return nil, false
	}
}

// configHeaders 从渠道配置里取请求头表，缺失时返回空表。
func configHeaders(raw map[string]any, key string) map[string]string {
	headers := map[string]string{}
	switch value := raw[key].(type) {
	case map[string]any:
		for name, item := range value {
			if text, ok := item.(string); ok {
				headers[name] = text
			}
		}
	case map[string]string:
		for name, text := range value {
			headers[name] = text
		}
	}
	return headers
}
