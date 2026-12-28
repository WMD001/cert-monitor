package notifier

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/domain"
)

// defaultWebhookTimeoutMs Webhook 请求的默认超时（毫秒）。
const defaultWebhookTimeoutMs = 15_000

// httpURLPattern 校验 Webhook 地址，必须是 http/https。
var httpURLPattern = regexp.MustCompile(`(?i)^https?://`)

// WebhookConfig Webhook 渠道配置。
type WebhookConfig struct {
	// URL 回调地址
	URL string
	// Method 请求方法，默认 POST
	Method string
	// Headers 自定义请求头，会覆盖默认头
	Headers map[string]string
	// Secret 签名密钥，非空时请求体附带 HMAC-SHA256 签名，便于接收方验签
	Secret string
}

// ParseWebhookConfig 解析 Webhook 渠道配置。
func ParseWebhookConfig(raw map[string]any) (WebhookConfig, error) {
	url := configString(raw, "url")
	if url == "" || !httpURLPattern.MatchString(url) {
		return WebhookConfig{}, errors.New("Webhook 配置不完整：需要合法的 http/https 地址")
	}

	method := configString(raw, "method")
	if method == "" {
		method = "POST"
	}

	return WebhookConfig{
		URL:     url,
		Method:  method,
		Headers: configHeaders(raw, "headers"),
		Secret:  configString(raw, "secret"),
	}, nil
}

// SendWebhook 把通知负载 POST/PUT 到配置的地址。
//
// timeoutMs 是请求超时，传 0 表示用默认的 15 秒。
func SendWebhook(cfg WebhookConfig, payload Payload, timeoutMs int) error {
	if timeoutMs <= 0 {
		timeoutMs = defaultWebhookTimeoutMs
	}

	body, err := marshalWebhookBody(payload)
	if err != nil {
		return fmt.Errorf("序列化 Webhook 请求体失败：%w", err)
	}

	method := cfg.Method
	if method == "" {
		method = "POST"
	}
	request, err := http.NewRequest(method, cfg.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("构造 Webhook 请求失败：%w", err)
	}
	request.Header.Set("content-type", "application/json")
	request.Header.Set("user-agent", "cert-monitor/0.1")
	// 自定义头覆盖默认头，顺序与 TypeScript 版的展开顺序一致
	for name, value := range cfg.Headers {
		request.Header.Set(name, value)
	}
	if cfg.Secret != "" {
		mac := hmac.New(sha256.New, []byte(cfg.Secret))
		mac.Write(body)
		request.Header.Set("x-cert-monitor-signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}

	client := &http.Client{Timeout: time.Duration(timeoutMs) * time.Millisecond}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("Webhook 请求失败：%w", err)
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode > 299 {
		detail := readErrorDetail(response.Body)
		if detail != "" {
			return fmt.Errorf("Webhook 返回 %d: %s", response.StatusCode, detail)
		}
		return fmt.Errorf("Webhook 返回 %d", response.StatusCode)
	}
	return nil
}

// marshalWebhookBody 序列化请求体。
//
// 字段顺序与 TypeScript 版 JSON.stringify 的字面量顺序一致：
// 接收方可能直接对原始字节验签，顺序变了签名就对不上，
// 所以这里用匿名结构体而不是 map（map 会被排序）。
func marshalWebhookBody(payload Payload) ([]byte, error) {
	type monitor struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Host string `json:"host"`
		Port int    `json:"port"`
	}

	body := struct {
		EventID        int64                `json:"eventId"`
		Monitor        monitor              `json:"monitor"`
		Title          string               `json:"title"`
		Message        string               `json:"message"`
		Severity       domain.Severity      `json:"severity"`
		Status         domain.MonitorStatus `json:"status"`
		ExpiresAt      *string              `json:"expiresAt"`
		DaysRemaining  *float64             `json:"daysRemaining"`
		Fingerprint256 *string              `json:"fingerprint256"`
		OccurredAt     string               `json:"occurredAt"`
	}{
		EventID: payload.EventID,
		Monitor: monitor{
			ID:   payload.MonitorID,
			Name: payload.MonitorName,
			Host: payload.Host,
			Port: payload.Port,
		},
		Title:          payload.Title,
		Message:        payload.Message,
		Severity:       payload.Severity,
		Status:         payload.Status,
		ExpiresAt:      payload.ExpiresAt,
		DaysRemaining:  payload.DaysRemaining,
		Fingerprint256: payload.Fingerprint256,
		OccurredAt:     payload.OccurredAt,
	}

	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	// 关掉 HTML 转义：TypeScript 版的 JSON.stringify 不转义 < > &
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(body); err != nil {
		return nil, err
	}
	// Encoder 会补一个换行，JSON.stringify 不会
	return bytes.TrimRight(buffer.Bytes(), "\n"), nil
}

// readErrorDetail 读取错误响应正文，最多取前 200 个字符。
func readErrorDetail(body io.Reader) string {
	raw, err := io.ReadAll(io.LimitReader(body, 1024))
	if err != nil {
		return ""
	}
	runes := []rune(string(raw))
	if len(runes) > 200 {
		runes = runes[:200]
	}
	return string(runes)
}
