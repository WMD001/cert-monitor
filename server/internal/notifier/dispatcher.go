package notifier

import (
	"encoding/json"
	"fmt"

	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

// NotificationContext 一次通知的上下文。
//
// 与 Payload 的区别是这里不带标题与正文——标题正文由事件产生逻辑决定，
// 上下文只描述「哪个监控项、什么状态」。
type NotificationContext struct {
	EventID        int64
	MonitorID      int64
	MonitorName    string
	Host           string
	Port           int
	Status         domain.MonitorStatus
	Severity       domain.Severity
	ExpiresAt      *string
	DaysRemaining  *float64
	Fingerprint256 *string
}

// DispatchResult 一次派发的结果统计。
type DispatchResult struct {
	Sent    int `json:"sent"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

// DispatchEvent 把一个事件派发到所有启用的通知渠道。
//
// 渠道之间是并行派发的：邮件 SMTP 卡住不会拖住同批次的企业微信与 Webhook。
func DispatchEvent(db *store.DB, context NotificationContext, title string, message string, baseURL string) DispatchResult {
	channels, err := store.ListChannels(db)
	if err != nil {
		return DispatchResult{}
	}

	result := DispatchResult{}

	eligible := []domain.Channel{}
	for _, channel := range channels {
		if channel.Enabled != 1 {
			result.Skipped++
			continue
		}
		if domain.SeverityRank[context.Severity] < domain.SeverityRank[channel.MinSeverity] {
			result.Skipped++
			continue
		}
		eligible = append(eligible, channel)
	}

	payload := Payload{
		EventID:        context.EventID,
		MonitorID:      context.MonitorID,
		MonitorName:    context.MonitorName,
		Host:           context.Host,
		Port:           context.Port,
		Title:          title,
		Message:        message,
		Severity:       context.Severity,
		Status:         context.Status,
		ExpiresAt:      context.ExpiresAt,
		DaysRemaining:  context.DaysRemaining,
		Fingerprint256: context.Fingerprint256,
		OccurredAt:     store.NowISO(),
	}

	type outcome struct {
		channelID int64
		ok        bool
	}

	outcomes := make([]outcome, len(eligible))
	done := make(chan int, len(eligible))

	for index, channel := range eligible {
		go func(index int, channel domain.Channel) {
			ok := dispatchToChannel(db, channel, payload, baseURL)
			outcomes[index] = outcome{channelID: channel.ID, ok: ok}
			done <- index
		}(index, channel)
	}

	for range eligible {
		<-done
	}

	for _, item := range outcomes {
		if item.ok {
			result.Sent++
		} else {
			result.Failed++
		}
	}

	if result.Sent > 0 {
		_ = store.MarkEventNotified(db, context.EventID)
	}
	return result
}

// dispatchToChannel 派发到单个渠道，返回是否发送成功。
func dispatchToChannel(db *store.DB, channel domain.Channel, payload Payload, baseURL string) bool {
	err := sendToChannel(channel, payload, baseURL)
	if err != nil {
		detail := err.Error()
		_ = store.InsertNotificationLog(db, channel.ID, &payload.EventID, store.NotificationFailed, &detail)
		return false
	}
	_ = store.InsertNotificationLog(db, channel.ID, &payload.EventID, store.NotificationSent, nil)
	return true
}

// sendToChannel 按渠道类型把通知发出去。
func sendToChannel(channel domain.Channel, payload Payload, baseURL string) error {
	var raw map[string]any
	if err := json.Unmarshal([]byte(channel.Config), &raw); err != nil {
		return fmt.Errorf("渠道配置不是合法 JSON")
	}

	switch channel.Type {
	case domain.ChannelEmail:
		config, err := ParseEmailConfig(raw)
		if err != nil {
			return err
		}
		return SendEmail(config, payload, emailTimeoutMs)
	case domain.ChannelWebhook:
		config, err := ParseWebhookConfig(raw)
		if err != nil {
			return err
		}
		return SendWebhook(config, payload, webhookTimeoutMs)
	case domain.ChannelWeCom:
		config, err := ParseWeComConfig(raw)
		if err != nil {
			return err
		}
		return SendWeCom(config, payload, baseURL, weComTimeoutMs)
	default:
		return fmt.Errorf("未知渠道类型：%s", channel.Type)
	}
}

// 各渠道的默认超时（毫秒），与 TypeScript 版保持一致。
const (
	emailTimeoutMs   = 15_000
	webhookTimeoutMs = 15_000
	weComTimeoutMs   = 10_000
)
