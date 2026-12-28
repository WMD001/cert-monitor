package store

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/domain"
)

// Prometheus 文本曝光格式（version 0.0.4）渲染器。
//
// 只暴露「数值 + 低基数标签」：证书链、SAN 列表、事件详情等结构化信息
// 仍然留在 SQLite 里，这里不做冗余复制。

// statusValues 状态标签取值：六种真实状态 + 从未检测。
var statusValues = append(append([]domain.MonitorStatus{}, domain.MonitorStatuses...), domain.StatusUnchecked)

// severityValues 严重级别标签取值：三种级别 + 从未检测。
var severityValues = append(append([]domain.Severity{}, domain.Severities...), domain.SeverityUnchecked)

// channelTypeValues 渠道类型标签取值：三种渠道 + 渠道已删除的孤儿记录。
var channelTypeValues = append(append([]domain.ChannelType{}, domain.ChannelTypes...), "unknown")

// notificationStatusValues 推送结果标签取值。
var notificationStatusValues = []string{NotificationSent, NotificationFailed}

// MetricSample 单个指标样本。
type MetricSample struct {
	// Labels 标签键值对，顺序即输出顺序
	Labels [][2]string
	// Value 样本值
	Value float64
}

// MetricFamily 一个指标族。
type MetricFamily struct {
	Name    string
	Help    string
	Type    string
	Samples []MetricSample
}

// EscapeLabelValue 标签值转义：反斜杠、双引号、换行。
func EscapeLabelValue(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, "\n", `\n`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	return value
}

// EscapeHelp HELP 文本转义：反斜杠与换行（双引号在 HELP 里无需转义）。
func EscapeHelp(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, "\n", `\n`)
	return value
}

// FormatNumber 数值格式化：Prometheus 认 +Inf / -Inf / NaN，其余保留有限精度。
func FormatNumber(value float64) string {
	if math.IsNaN(value) {
		return "NaN"
	}
	if math.IsInf(value, 1) {
		return "+Inf"
	}
	if math.IsInf(value, -1) {
		return "-Inf"
	}
	if value == math.Trunc(value) {
		return strconv.FormatFloat(value, 'f', -1, 64)
	}
	return strconv.FormatFloat(math.Round(value*1000)/1000, 'f', -1, 64)
}

// FormatLabels 标签序列化；空值标签直接省略（Prometheus 中等价于不存在）。
func FormatLabels(labels [][2]string) string {
	entries := make([]string, 0, len(labels))
	for _, label := range labels {
		if label[1] == "" {
			continue
		}
		entries = append(entries, label[0]+`="`+EscapeLabelValue(label[1])+`"`)
	}
	if len(entries) == 0 {
		return ""
	}
	return "{" + strings.Join(entries, ",") + "}"
}

// RenderFamily 渲染单个指标族：HELP / TYPE / 各样本行。
func RenderFamily(family MetricFamily) string {
	lines := []string{
		"# HELP " + family.Name + " " + EscapeHelp(family.Help),
		"# TYPE " + family.Name + " " + family.Type,
	}
	for _, sample := range family.Samples {
		lines = append(lines, family.Name+FormatLabels(sample.Labels)+" "+FormatNumber(sample.Value))
	}
	return strings.Join(lines, "\n")
}

// ToEpochSeconds ISO 时间串转 Unix 秒；无法解析时返回 nil。
func ToEpochSeconds(value string) *float64 {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return nil
	}
	seconds := float64(parsed.Unix())
	return &seconds
}

// monitorLabels 单个监控项的公共标签，作为时间序列的稳定标识。
func monitorLabels(monitor domain.Monitor) [][2]string {
	enabled := "false"
	if monitor.Enabled == 1 {
		enabled = "true"
	}
	return [][2]string{
		{"id", strconv.FormatInt(monitor.ID, 10)},
		{"host", monitor.Host},
		{"port", strconv.Itoa(monitor.Port)},
		{"name", monitor.Name},
		{"enabled", enabled},
	}
}

// isMonitorUp 上一次检测是否成功。
//
// 过期、不受信、域名不匹配都说明握手成功拿到了证书，只有无法连接才算失败；
// 从未检测过也算不可用（up = 0）。
func isMonitorUp(monitor domain.Monitor) bool {
	if monitor.CurrentStatus == nil {
		return false
	}
	return *monitor.CurrentStatus != domain.StatusUnreachable
}

// withLabel 在已有标签后面追加一个标签。
func withLabel(labels [][2]string, key string, value string) [][2]string {
	result := make([][2]string, 0, len(labels)+1)
	result = append(result, labels...)
	result = append(result, [2]string{key, value})
	return result
}

// RenderMetrics 生成完整的 Prometheus 文本曝光内容。
func RenderMetrics(ex Execer) (string, error) {
	monitors, err := ListMonitors(ex)
	if err != nil {
		return "", err
	}
	statusCounts, err := CountMonitorsByStatus(ex)
	if err != nil {
		return "", err
	}
	eventCounts, err := CountEventsByType(ex)
	if err != nil {
		return "", err
	}
	notificationCounts, err := CountNotificationLogsByStatus(ex)
	if err != nil {
		return "", err
	}
	unacknowledged, err := CountUnacknowledgedEvents(ex)
	if err != nil {
		return "", err
	}

	families := []MetricFamily{}

	families = append(families, MetricFamily{
		Name: "cert_monitors",
		Help: "监控目标总数",
		Type: "gauge",
		Samples: []MetricSample{
			{Value: float64(len(monitors))},
		},
	})

	enabledCount := 0
	for _, monitor := range monitors {
		if monitor.Enabled == 1 {
			enabledCount++
		}
	}
	families = append(families, MetricFamily{
		Name: "cert_monitors_enabled",
		Help: "已启用的监控目标数",
		Type: "gauge",
		Samples: []MetricSample{
			{Value: float64(enabledCount)},
		},
	})

	statusSamples := []MetricSample{}
	for _, status := range statusValues {
		statusSamples = append(statusSamples, MetricSample{
			Labels: [][2]string{{"status", string(status)}},
			Value:  float64(statusCounts[string(status)]),
		})
	}
	families = append(families, MetricFamily{
		Name:    "cert_monitors_by_status",
		Help:    "按当前状态统计的监控目标数",
		Type:    "gauge",
		Samples: statusSamples,
	})

	eventSamples := []MetricSample{}
	for _, eventType := range domain.EventTypes {
		eventSamples = append(eventSamples, MetricSample{
			Labels: [][2]string{{"type", string(eventType)}},
			Value:  float64(eventCounts[string(eventType)]),
		})
	}
	families = append(families, MetricFamily{
		Name:    "cert_events",
		Help:    "按事件类型统计的事件数",
		Type:    "gauge",
		Samples: eventSamples,
	})

	families = append(families, MetricFamily{
		Name: "cert_events_unacknowledged",
		Help: "尚未确认的事件数",
		Type: "gauge",
		Samples: []MetricSample{
			{Value: float64(unacknowledged)},
		},
	})

	notificationMap := map[string]float64{}
	for _, row := range notificationCounts {
		notificationMap[row.Status+"|"+row.ChannelType] = float64(row.Count)
	}

	notificationSamples := []MetricSample{}
	for _, status := range notificationStatusValues {
		for _, channelType := range channelTypeValues {
			notificationSamples = append(notificationSamples, MetricSample{
				Labels: [][2]string{{"status", status}, {"channel_type", string(channelType)}},
				Value:  notificationMap[status+"|"+string(channelType)],
			})
		}
	}
	families = append(families, MetricFamily{
		Name:    "cert_notification_logs",
		Help:    "按推送结果统计的通知记录数",
		Type:    "gauge",
		Samples: notificationSamples,
	})

	upSamples := []MetricSample{}
	daysSamples := []MetricSample{}
	expiresSamples := []MetricSample{}
	checkedSamples := []MetricSample{}
	statusOneHot := []MetricSample{}
	severityOneHot := []MetricSample{}

	for _, monitor := range monitors {
		labels := monitorLabels(monitor)

		upValue := 0.0
		if isMonitorUp(monitor) {
			upValue = 1
		}
		upSamples = append(upSamples, MetricSample{Labels: labels, Value: upValue})

		// 天数缺失（从未检测 / 无法连接）时不产出样本，
		// 让这条时间序列在 Prometheus 里自然过期，而不是写一个假的 0。
		if monitor.DaysRemaining != nil {
			daysSamples = append(daysSamples, MetricSample{Labels: labels, Value: *monitor.DaysRemaining})
		}

		if monitor.CurrentExpiresAt != nil {
			if timestamp := ToEpochSeconds(*monitor.CurrentExpiresAt); timestamp != nil {
				expiresSamples = append(expiresSamples, MetricSample{Labels: labels, Value: *timestamp})
			}
		}

		if monitor.LastCheckedAt != nil {
			if timestamp := ToEpochSeconds(*monitor.LastCheckedAt); timestamp != nil {
				checkedSamples = append(checkedSamples, MetricSample{Labels: labels, Value: *timestamp})
			}
		}

		// 状态与级别用 one-hot 表达：当前取值记 1，其余记 0。
		currentStatus := string(domain.StatusUnchecked)
		if monitor.CurrentStatus != nil {
			currentStatus = string(*monitor.CurrentStatus)
		}
		for _, candidate := range statusValues {
			value := 0.0
			if string(candidate) == currentStatus {
				value = 1
			}
			statusOneHot = append(statusOneHot, MetricSample{
				Labels: withLabel(labels, "status", string(candidate)),
				Value:  value,
			})
		}

		currentSeverity := string(domain.SeverityUnchecked)
		if monitor.CurrentSeverity != nil {
			currentSeverity = string(*monitor.CurrentSeverity)
		}
		for _, candidate := range severityValues {
			value := 0.0
			if string(candidate) == currentSeverity {
				value = 1
			}
			severityOneHot = append(severityOneHot, MetricSample{
				Labels: withLabel(labels, "severity", string(candidate)),
				Value:  value,
			})
		}
	}

	families = append(families, MetricFamily{
		Name:    "cert_monitor_up",
		Help:    "上次检测是否成功（1 成功，0 失败或从未检测）",
		Type:    "gauge",
		Samples: upSamples,
	})
	families = append(families, MetricFamily{
		Name:    "cert_days_remaining",
		Help:    "证书剩余天数，负数表示已经过期",
		Type:    "gauge",
		Samples: daysSamples,
	})
	families = append(families, MetricFamily{
		Name:    "cert_expires_at_timestamp_seconds",
		Help:    "证书到期时间的 Unix 时间戳（秒）",
		Type:    "gauge",
		Samples: expiresSamples,
	})
	families = append(families, MetricFamily{
		Name:    "cert_last_check_timestamp_seconds",
		Help:    "上次检测时间的 Unix 时间戳（秒）",
		Type:    "gauge",
		Samples: checkedSamples,
	})
	families = append(families, MetricFamily{
		Name:    "cert_status",
		Help:    "当前证书状态，one-hot：当前状态为 1，其余为 0",
		Type:    "gauge",
		Samples: statusOneHot,
	})
	families = append(families, MetricFamily{
		Name:    "cert_severity",
		Help:    "当前严重级别，one-hot：当前级别为 1，其余为 0",
		Type:    "gauge",
		Samples: severityOneHot,
	})

	rendered := make([]string, 0, len(families))
	for _, family := range families {
		rendered = append(rendered, RenderFamily(family))
	}
	return strings.Join(rendered, "\n\n") + "\n", nil
}
