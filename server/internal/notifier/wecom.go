package notifier

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/lib"
)

// defaultWeComTimeoutMs 企业微信推送的默认超时（毫秒）。
const defaultWeComTimeoutMs = 10_000

// defaultWeComEndpoint 企业微信群机器人的默认回调地址。
const defaultWeComEndpoint = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send"

// weComKeyPattern 从粘贴内容里抠出机器人 key。
var weComKeyPattern = regexp.MustCompile(`[?&]key=([^&#\s]+)`)

// placeholderPattern 模板占位符，只认小写字母与下划线。
var placeholderPattern = regexp.MustCompile(`\{\{\s*([a-z_]+)\s*\}\}`)

// errorHints 企业微信常见错误码，便于直接看出问题原因。
var errorHints = map[int]string{
	40001: "密钥不正确，请检查机器人 key",
	40007: "无效的 webhook key",
	41001: "缺少 access_token",
	45009: "接口调用超过限制（每个机器人每分钟 20 条）",
	45011: "API 调用太频繁，请稍后再试",
	93000: "无效的 webhook url，请确认 key 是否填错",
}

// severityText 严重级别的中文文案。
var severityText = map[domain.Severity]string{
	domain.SeverityInfo:     "提示",
	domain.SeverityWarning:  "警告",
	domain.SeverityCritical: "严重",
}

// severityColor 企业微信 markdown 支持的字体颜色只有 info / comment / warn。
var severityColor = map[domain.Severity]string{
	domain.SeverityInfo:     "info",
	domain.SeverityWarning:  "warn",
	domain.SeverityCritical: "warn",
}

// DefaultWeComTemplate 默认的 Markdown 消息模板。
//
// 占位符语法 {{name}}，字段为空时该行整体不显示。
const DefaultWeComTemplate = `## {{title}}

> **监控目标**：{{monitor_name}}
> **地址**：{{host}}:{{port}}
> **状态**：<font color="{{status_color}}">{{status}} · {{severity}}</font>
> **到期时间**：{{expires_at}}
> **剩余天数**：{{days_remaining}}
> **证书指纹**：{{fingerprint}}
> **发生时间**：{{occurred_at}}

{{message}}

[查看监控详情]({{link}})`

// Placeholder 模板中可用的占位符。
type Placeholder struct {
	// Name 占位符名称
	Name string
	// Desc 中文说明，给前端展示用
	Desc string
}

// WeComPlaceholders 模板中可用的占位符。
var WeComPlaceholders = []Placeholder{
	{Name: "title", Desc: "事件标题"},
	{Name: "monitor_name", Desc: "监控名称"},
	{Name: "host", Desc: "域名或 IP"},
	{Name: "port", Desc: "端口"},
	{Name: "status", Desc: "状态（中文）"},
	{Name: "status_raw", Desc: "状态（英文标识）"},
	{Name: "severity", Desc: "严重级别（中文）"},
	{Name: "severity_raw", Desc: "严重级别（英文标识）"},
	{Name: "status_color", Desc: "企业微信字体颜色"},
	{Name: "expires_at", Desc: "证书到期时间"},
	{Name: "days_remaining", Desc: "剩余天数"},
	{Name: "fingerprint", Desc: "证书指纹"},
	{Name: "occurred_at", Desc: "事件发生时间"},
	{Name: "message", Desc: "检测结论"},
	{Name: "link", Desc: "监控详情页链接"},
}

// WeComConfig 企业微信渠道配置。
type WeComConfig struct {
	// Key 群机器人 key
	Key string
	// URL 完整回调地址，走企业内部代理时使用；留空则用官方地址拼 key
	URL string
	// MsgType 消息类型，text 或 markdown，默认 markdown
	MsgType string
	// Template 自定义 Markdown 模板，留空使用默认模板
	Template string
}

// ExtractWeComKey 从用户粘贴的内容里取出机器人 key。
//
// 支持三种写法：
// - 完整地址 https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=xxxx
// - 带查询串的任意地址 ?key=xxxx
// - 纯 key xxxx
func ExtractWeComKey(input string) string {
	value := strings.TrimSpace(input)
	if value == "" {
		return ""
	}
	if matched := weComKeyPattern.FindStringSubmatch(value); len(matched) > 1 && matched[1] != "" {
		return matched[1]
	}
	return value
}

// ParseWeComConfig 解析企业微信渠道配置。
func ParseWeComConfig(raw map[string]any) (WeComConfig, error) {
	pasted := strings.TrimSpace(configString(raw, "key"))
	configuredURL := strings.TrimSpace(configString(raw, "url"))
	template := configString(raw, "template")

	key := ExtractWeComKey(pasted)
	// 粘贴的是完整地址时，直接沿用该地址作为回调地址
	url := configuredURL
	if url == "" && strings.HasPrefix(pasted, "http") {
		url = pasted
	}
	if key == "" {
		return WeComConfig{}, errors.New("企业微信配置不完整：需要机器人 webhook 地址或 key")
	}

	// msgtype 只有 text 才用 text，其它一律走 markdown
	msgtype := "markdown"
	if configString(raw, "msgtype") == "text" {
		msgtype = "text"
	}

	config := WeComConfig{
		Key:     key,
		URL:     url,
		MsgType: msgtype,
	}
	if strings.TrimSpace(template) != "" {
		config.Template = template
	}
	return config, nil
}

// RenderTemplate 渲染模板。
//
// 规则：某一行的占位符取到空值时，整行不显示。
// 这样 `> **到期时间**：{{expires_at}}` 在证书没有到期时间时会自然消失，
// 而不是留下一行空标签。未知占位符原样保留，避免拼错时静默丢内容。
func RenderTemplate(template string, values map[string]string) string {
	output := make([]string, 0, 8)

	for _, line := range strings.Split(template, "\n") {
		dropLine := false
		rendered := placeholderPattern.ReplaceAllStringFunc(line, func(match string) string {
			name := placeholderPattern.FindStringSubmatch(match)[1]
			value, ok := values[name]
			if !ok {
				return match
			}
			if value == "" {
				dropLine = true
			}
			return value
		})
		if dropLine {
			continue
		}
		output = append(output, rendered)
	}

	return strings.TrimSpace(strings.Join(output, "\n"))
}

// BuildWeComMarkdown 渲染 markdown 消息。
//
// template 为空白时退回默认模板。
func BuildWeComMarkdown(payload Payload, baseURL string, template string) string {
	source := template
	if strings.TrimSpace(template) == "" {
		source = DefaultWeComTemplate
	}
	return RenderTemplate(source, buildValues(payload, baseURL))
}

// BuildWeComText 渲染 text 消息。
func BuildWeComText(payload Payload, baseURL string) string {
	values := buildValues(payload, baseURL)
	lines := []string{
		payload.Title,
		"",
		fmt.Sprintf("监控目标：%s (%s:%d)", payload.MonitorName, payload.Host, payload.Port),
		fmt.Sprintf("状态：%s · %s", values["status"], values["severity"]),
	}
	if values["expires_at"] != "" {
		lines = append(lines, "到期时间："+values["expires_at"])
	}
	if values["days_remaining"] != "" {
		lines = append(lines, "剩余天数："+values["days_remaining"])
	}
	if values["fingerprint"] != "" {
		lines = append(lines, "证书指纹："+values["fingerprint"])
	}
	lines = append(lines, "发生时间："+values["occurred_at"])
	if payload.Message != "" {
		lines = append(lines, "", payload.Message)
	}
	if values["link"] != "" {
		lines = append(lines, "", values["link"])
	}
	return strings.Join(lines, "\n")
}

// SendWeCom 推送到企业微信群机器人。
//
// 关键点：企业微信在业务失败时同样返回 HTTP 200，错误信息在响应体的 errcode 里。
// 只判断 HTTP 状态码会把失败当成功，所以这里必须解析 errcode。
//
// timeoutMs 是请求超时，传 0 表示用默认的 10 秒。
func SendWeCom(cfg WeComConfig, payload Payload, baseURL string, timeoutMs int) error {
	if timeoutMs <= 0 {
		timeoutMs = defaultWeComTimeoutMs
	}

	endpoint := cfg.URL
	if endpoint == "" {
		endpoint = defaultWeComEndpoint + "?key=" + url.QueryEscape(cfg.Key)
	}

	body, err := marshalWeComBody(cfg, payload, baseURL)
	if err != nil {
		return fmt.Errorf("序列化企业微信请求体失败：%w", err)
	}

	request, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("构造企业微信请求失败：%w", err)
	}
	request.Header.Set("content-type", "application/json")

	client := &http.Client{Timeout: time.Duration(timeoutMs) * time.Millisecond}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("企业微信请求失败：%w", err)
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode > 299 {
		detail := readErrorDetail(response.Body)
		if detail != "" {
			return fmt.Errorf("企业微信返回 HTTP %d：%s", response.StatusCode, detail)
		}
		return fmt.Errorf("企业微信返回 HTTP %d", response.StatusCode)
	}

	var raw json.RawMessage
	if err := json.NewDecoder(response.Body).Decode(&raw); err != nil {
		return errors.New("企业微信返回了无法解析的响应体")
	}
	var result struct {
		Errcode *int    `json:"errcode"`
		Errmsg  *string `json:"errmsg"`
	}
	// 解析不出 errcode 就当作没有错误码：与 TypeScript 版 typeof 判断一致
	_ = json.Unmarshal(raw, &result)
	if result.Errcode != nil && *result.Errcode != 0 {
		message := "未知错误"
		if result.Errmsg != nil {
			message = *result.Errmsg
		}
		hint := errorHints[*result.Errcode]
		if hint != "" {
			return fmt.Errorf("企业微信返回错误 %d：%s（%s）", *result.Errcode, message, hint)
		}
		return fmt.Errorf("企业微信返回错误 %d：%s", *result.Errcode, message)
	}
	return nil
}

// weComTextBody text 模式的请求体。
type weComTextBody struct {
	MsgType string `json:"msgtype"`
	Text    struct {
		Content string `json:"content"`
	} `json:"text"`
}

// weComMarkdownBody markdown 模式的请求体。
type weComMarkdownBody struct {
	MsgType  string `json:"msgtype"`
	Markdown struct {
		Content string `json:"content"`
	} `json:"markdown"`
}

// marshalWeComBody 按消息类型组装请求体。
func marshalWeComBody(cfg WeComConfig, payload Payload, baseURL string) ([]byte, error) {
	if cfg.MsgType == "text" {
		body := weComTextBody{MsgType: "text"}
		body.Text.Content = BuildWeComText(payload, baseURL)
		return json.Marshal(body)
	}
	body := weComMarkdownBody{MsgType: "markdown"}
	body.Markdown.Content = BuildWeComMarkdown(payload, baseURL, cfg.Template)
	return json.Marshal(body)
}

// buildValues 收集模板里各占位符的取值。
func buildValues(payload Payload, baseURL string) map[string]string {
	return map[string]string{
		"title":          payload.Title,
		"monitor_name":   payload.MonitorName,
		"host":           payload.Host,
		"port":           strconv.Itoa(payload.Port),
		"status":         domain.StatusLabels[payload.Status],
		"status_raw":     string(payload.Status),
		"severity":       severityText[payload.Severity],
		"severity_raw":   string(payload.Severity),
		"status_color":   severityColor[payload.Severity],
		"expires_at":     formatOptionalDateTime(payload.ExpiresAt),
		"days_remaining": optionalDays(payload.DaysRemaining),
		"fingerprint":    optionalString(payload.Fingerprint256),
		"occurred_at":    lib.FormatLocalDateTime(payload.OccurredAt),
		"message":        payload.Message,
		"link":           detailURL(payload, baseURL),
	}
}

// detailURL 面板详情页地址；未配置站点根地址时为空。
func detailURL(payload Payload, baseURL string) string {
	root := strings.TrimSpace(baseURL)
	if root == "" {
		return ""
	}
	return fmt.Sprintf("%s/monitors/%d", strings.TrimRight(root, "/"), payload.MonitorID)
}

// formatOptionalDateTime 格式化可选的到期时间，缺值时返回空串。
func formatOptionalDateTime(value *string) string {
	text := optionalString(value)
	if text == "" {
		return ""
	}
	return lib.FormatLocalDateTime(text)
}
