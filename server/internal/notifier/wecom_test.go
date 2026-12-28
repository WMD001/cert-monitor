package notifier

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/domain"
)

// testPayload 与 TypeScript 版 notifier__wecom.test.ts 里的样例数据一致。
func testPayload() Payload {
	expiresAt := "2027-01-24T02:32:55.000Z"
	fingerprint := "CA:56:88:C5"
	days := float64(30)
	return Payload{
		EventID:        12,
		MonitorID:      7,
		MonitorName:    "官网主站",
		Host:           "www.example.com",
		Port:           443,
		Title:          "官网主站 证书状态变更为即将过期",
		Message:        "检测结论：证书将在 30 天后到期",
		Severity:       domain.SeverityWarning,
		Status:         domain.StatusExpiringSoon,
		ExpiresAt:      &expiresAt,
		DaysRemaining:  &days,
		Fingerprint256: &fingerprint,
		OccurredAt:     "2026-12-25T02:30:00.000Z",
	}
}

// TestWeComMarkdownContainsKeyFields markdown 消息包含关键字段。
func TestWeComMarkdownContainsKeyFields(t *testing.T) {
	content := BuildWeComMarkdown(testPayload(), "", "")

	patterns := []string{
		`^## 官网主站 证书状态变更为即将过期`,
		`\*\*监控目标\*\*：官网主站`,
		`\*\*地址\*\*：www\.example\.com:443`,
		`即将过期 · 警告`,
		`\*\*到期时间\*\*：\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}`,
		`\*\*剩余天数\*\*：30`,
		`\*\*证书指纹\*\*：CA:56:88:C5`,
		`检测结论：证书将在 30 天后到期`,
	}
	for _, pattern := range patterns {
		if !regexp.MustCompile(pattern).MatchString(content) {
			t.Errorf("markdown 内容 %q 未匹配 %q", content, pattern)
		}
	}
}

// TestWeComMarkdownQuoteLinesStayTogether 引用块字段必须连续，避免企业微信把引用拆散。
func TestWeComMarkdownQuoteLinesStayTogether(t *testing.T) {
	content := BuildWeComMarkdown(testPayload(), "", "")

	quoteLines := 0
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "> ") {
			quoteLines++
		}
	}
	if quoteLines < 5 {
		t.Errorf("期望至少 5 行引用，实际 %d", quoteLines)
	}

	first := strings.Index(content, "> ")
	if first < 0 {
		t.Fatalf("markdown 内容 %q 里找不到引用行", content)
	}
	second := strings.Index(content[first+1:], "> ")
	if second < 0 {
		t.Fatalf("markdown 内容 %q 里只有一行引用", content)
	}
	second += first + 1
	if strings.Contains(content[first:second], "\n\n") {
		t.Error("引用行之间不能有空行")
	}
}

// TestWeComMarkdownWithBaseURLHasLink 配置了 baseUrl 时附带详情链接。
func TestWeComMarkdownWithBaseURLHasLink(t *testing.T) {
	content := BuildWeComMarkdown(testPayload(), "http://127.0.0.1:3000", "")
	pattern := `\[查看监控详情\]\(http://127\.0\.0\.1:3000/monitors/7\)`
	if !regexp.MustCompile(pattern).MatchString(content) {
		t.Errorf("markdown 内容 %q 未匹配 %q", content, pattern)
	}
}

// TestWeComMarkdownWithoutBaseURLHasNoLink 未配置 baseUrl 时不附带链接。
func TestWeComMarkdownWithoutBaseURLHasNoLink(t *testing.T) {
	content := BuildWeComMarkdown(testPayload(), "", "")
	if strings.Contains(content, "查看监控详情") {
		t.Errorf("markdown 内容 %q 不该带查看监控详情", content)
	}
	if strings.Contains(content, "monitors/") {
		t.Errorf("markdown 内容 %q 不该带 monitors/ 链接", content)
	}
}

// TestWeComMarkdownBaseURLTrailingSlash baseUrl 末尾斜杠不会产生双斜杠。
func TestWeComMarkdownBaseURLTrailingSlash(t *testing.T) {
	content := BuildWeComMarkdown(testPayload(), "http://127.0.0.1:3000/", "")
	if !regexp.MustCompile(`/monitors/7\)`).MatchString(content) {
		t.Errorf("markdown 内容 %q 缺少 /monitors/7)", content)
	}
	if regexp.MustCompile(`//monitors`).MatchString(content) {
		t.Errorf("markdown 内容 %q 出现了双斜杠", content)
	}
}

// TestWeComTextContainsAllFields text 消息内容完整。
func TestWeComTextContainsAllFields(t *testing.T) {
	content := BuildWeComText(testPayload(), "")

	patterns := []string{
		`监控目标：官网主站 \(www\.example\.com:443\)`,
		`状态：即将过期 · 警告`,
		`剩余天数：30`,
		`证书指纹：CA:56:88:C5`,
	}
	for _, pattern := range patterns {
		if !regexp.MustCompile(pattern).MatchString(content) {
			t.Errorf("text 内容 %q 未匹配 %q", content, pattern)
		}
	}
	if strings.Contains(content, "##") {
		t.Errorf("text 内容 %q 不该包含 markdown 标题", content)
	}
}

// TestWeComCriticalSeverityUsesWarnColor 严重级别使用 warn 字体颜色。
func TestWeComCriticalSeverityUsesWarnColor(t *testing.T) {
	payload := testPayload()
	payload.Severity = domain.SeverityCritical
	payload.Status = domain.StatusExpired

	content := BuildWeComMarkdown(payload, "", "")
	if !strings.Contains(content, `<font color="warn">已过期 · 严重</font>`) {
		t.Errorf("markdown 内容 %q 缺少 warn 字体的严重状态", content)
	}
}

// TestParseWeComConfigMissingKey 配置解析：缺少 key 时报错。
func TestParseWeComConfigMissingKey(t *testing.T) {
	_, err := ParseWeComConfig(map[string]any{})
	if err == nil {
		t.Fatal("缺少 key 时应当报错")
	}
	if !strings.Contains(err.Error(), "需要机器人 webhook 地址或 key") {
		t.Errorf("错误信息 = %q，未包含期望文案", err.Error())
	}
}

// TestParseWeComConfigDefaultsToMarkdown 配置解析：默认使用 markdown。
func TestParseWeComConfigDefaultsToMarkdown(t *testing.T) {
	config, err := ParseWeComConfig(map[string]any{"key": "abc-123"})
	if err != nil {
		t.Fatalf("解析配置返回错误：%v", err)
	}
	if config.Key != "abc-123" {
		t.Errorf("key = %q，期望 abc-123", config.Key)
	}
	if config.MsgType != "markdown" {
		t.Errorf("msgtype = %q，期望 markdown", config.MsgType)
	}
}

// TestParseWeComConfigTextAndCustomURL 配置解析：支持指定 text 与自定义地址。
func TestParseWeComConfigTextAndCustomURL(t *testing.T) {
	config, err := ParseWeComConfig(map[string]any{
		"key":     "abc-123",
		"msgtype": "text",
		"url":     "https://proxy.internal/wecom",
	})
	if err != nil {
		t.Fatalf("解析配置返回错误：%v", err)
	}
	if config.MsgType != "text" {
		t.Errorf("msgtype = %q，期望 text", config.MsgType)
	}
	if config.URL != "https://proxy.internal/wecom" {
		t.Errorf("url = %q，期望 https://proxy.internal/wecom", config.URL)
	}
}

// TestExtractWeComKey 可以从完整 webhook 地址里取出 key。
func TestExtractWeComKey(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc-123", "abc-123"},
		{"https://proxy.internal/send?key=xyz&foo=1", "xyz"},
		{"abc-123", "abc-123"},
		{"  ", ""},
	}
	for _, item := range cases {
		if got := ExtractWeComKey(item.input); got != item.want {
			t.Errorf("ExtractWeComKey(%q) = %q，期望 %q", item.input, got, item.want)
		}
	}
}

// TestParseWeComConfigPastedFullURL 配置解析：粘贴完整地址时自动提取 key 并沿用该地址。
func TestParseWeComConfigPastedFullURL(t *testing.T) {
	fullURL := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc-123"
	config, err := ParseWeComConfig(map[string]any{"key": fullURL})
	if err != nil {
		t.Fatalf("解析配置返回错误：%v", err)
	}
	if config.Key != "abc-123" {
		t.Errorf("key = %q，期望 abc-123", config.Key)
	}
	if config.URL != fullURL {
		t.Errorf("url = %q，期望 %q", config.URL, fullURL)
	}
}

// TestParseWeComConfigExplicitURLWins 配置解析：显式配置的 url 优先于粘贴地址。
func TestParseWeComConfigExplicitURLWins(t *testing.T) {
	config, err := ParseWeComConfig(map[string]any{
		"key": "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc-123",
		"url": "https://proxy.internal/wecom",
	})
	if err != nil {
		t.Fatalf("解析配置返回错误：%v", err)
	}
	if config.URL != "https://proxy.internal/wecom" {
		t.Errorf("url = %q，期望 https://proxy.internal/wecom", config.URL)
	}
	if config.Key != "abc-123" {
		t.Errorf("key = %q，期望 abc-123", config.Key)
	}
}

// TestRenderTemplateDropsEmptyLine 模板渲染：字段为空时整行不显示。
func TestRenderTemplateDropsEmptyLine(t *testing.T) {
	rendered := RenderTemplate("A{{x}}B\nC{{y}}D", map[string]string{"x": "1", "y": ""})
	if rendered != "A1B" {
		t.Errorf("渲染结果 = %q，期望 A1B", rendered)
	}
}

// TestRenderTemplateKeepsUnknownPlaceholder 模板渲染：未知占位符原样保留。
func TestRenderTemplateKeepsUnknownPlaceholder(t *testing.T) {
	rendered := RenderTemplate("值 {{known}} / {{unknown}}", map[string]string{"known": "x"})
	if rendered != "值 x / {{unknown}}" {
		t.Errorf("渲染结果 = %q，期望 值 x / {{unknown}}", rendered)
	}
}

// TestBuildWeComMarkdownCustomTemplate 自定义模板会生效。
func TestBuildWeComMarkdownCustomTemplate(t *testing.T) {
	content := BuildWeComMarkdown(testPayload(), "", "## {{title}}\n\n目标：{{monitor_name}}")
	want := "## 官网主站 证书状态变更为即将过期\n\n目标：官网主站"
	if content != want {
		t.Errorf("渲染结果 = %q，期望 %q", content, want)
	}
}

// TestBuildWeComMarkdownCustomTemplateDropsEmptyLines 自定义模板中字段为空时对应行被丢弃。
func TestBuildWeComMarkdownCustomTemplateDropsEmptyLines(t *testing.T) {
	payload := testPayload()
	payload.ExpiresAt = nil
	payload.DaysRemaining = nil

	content := BuildWeComMarkdown(payload, "", "到期：{{expires_at}}\n剩余：{{days_remaining}}\n标题：{{title}}")
	want := "标题：官网主站 证书状态变更为即将过期"
	if content != want {
		t.Errorf("渲染结果 = %q，期望 %q", content, want)
	}
}

// TestBuildWeComMarkdownEmptyTemplateFallsBackToDefault 空模板退回默认模板。
func TestBuildWeComMarkdownEmptyTemplateFallsBackToDefault(t *testing.T) {
	content := BuildWeComMarkdown(testPayload(), "", "   ")
	if !strings.HasPrefix(content, "## 官网主站 证书状态变更为即将过期") {
		t.Errorf("渲染结果 = %q，未使用默认模板", content)
	}
	if !strings.Contains(content, "**剩余天数**：30") {
		t.Errorf("渲染结果 = %q，缺少剩余天数", content)
	}
}

// TestSendWeComFailsOnErrCode 企业微信业务失败时也返回 HTTP 200，必须看 errcode。
func TestSendWeComFailsOnErrCode(t *testing.T) {
	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &received)
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":40001,"errmsg":"invalid credential"}`))
	}))
	defer server.Close()

	config := WeComConfig{Key: "abc-123", URL: server.URL, MsgType: "markdown"}
	err := SendWeCom(config, testPayload(), "", 5000)
	if err == nil {
		t.Fatal("errcode 非 0 时应当报错")
	}
	want := "企业微信返回错误 40001：invalid credential（密钥不正确，请检查机器人 key）"
	if err.Error() != want {
		t.Errorf("错误信息 = %q，期望 %q", err.Error(), want)
	}
	if received["msgtype"] != "markdown" {
		t.Errorf("请求体 msgtype = %v，期望 markdown", received["msgtype"])
	}
}

// TestSendWeComSucceedsOnZeroErrCode errcode 为 0 时算成功。
func TestSendWeComSucceedsOnZeroErrCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer server.Close()

	config := WeComConfig{Key: "abc-123", URL: server.URL, MsgType: "text"}
	if err := SendWeCom(config, testPayload(), "", 5000); err != nil {
		t.Fatalf("SendWeCom 返回错误：%v", err)
	}
}

// TestSendWeComHTTPError 企业微信返回非 2xx 时报错并带上响应体。
func TestSendWeComHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("bad gateway"))
	}))
	defer server.Close()

	config := WeComConfig{Key: "abc-123", URL: server.URL}
	err := SendWeCom(config, testPayload(), "", 5000)
	if err == nil {
		t.Fatal("HTTP 非 2xx 时应当报错")
	}
	if err.Error() != "企业微信返回 HTTP 502：bad gateway" {
		t.Errorf("错误信息 = %q，期望 企业微信返回 HTTP 502：bad gateway", err.Error())
	}
}

// TestSendWebhookSignatureAndBodyOrder Webhook 的签名与请求体字段顺序。
func TestSendWebhookSignatureAndBodyOrder(t *testing.T) {
	const secret = "top-secret"

	var body []byte
	var signature string
	var contentType string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		signature = r.Header.Get("x-cert-monitor-signature")
		contentType = r.Header.Get("content-type")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	config := WebhookConfig{URL: server.URL, Method: "POST", Secret: secret}
	if err := SendWebhook(config, testPayload(), 5000); err != nil {
		t.Fatalf("SendWebhook 返回错误：%v", err)
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	wantSignature := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if signature != wantSignature {
		t.Errorf("签名 = %q，期望 %q", signature, wantSignature)
	}
	if contentType != "application/json" {
		t.Errorf("content-type = %q，期望 application/json", contentType)
	}

	wantBody := `{"eventId":12,"monitor":{"id":7,"name":"官网主站","host":"www.example.com","port":443},` +
		`"title":"官网主站 证书状态变更为即将过期","message":"检测结论：证书将在 30 天后到期",` +
		`"severity":"warning","status":"expiring_soon","expiresAt":"2027-01-24T02:32:55.000Z",` +
		`"daysRemaining":30,"fingerprint256":"CA:56:88:C5","occurredAt":"2026-12-25T02:30:00.000Z"}`
	if string(body) != wantBody {
		t.Errorf("请求体 = %s\n期望     = %s", body, wantBody)
	}
}

// TestSendWebhookHTTPError Webhook 返回非 2xx 时报错并带上响应体。
func TestSendWebhookHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer server.Close()

	config := WebhookConfig{URL: server.URL, Method: "POST"}
	err := SendWebhook(config, testPayload(), 5000)
	if err == nil {
		t.Fatal("HTTP 非 2xx 时应当报错")
	}
	if err.Error() != "Webhook 返回 500: boom" {
		t.Errorf("错误信息 = %q，期望 Webhook 返回 500: boom", err.Error())
	}
}

// TestParseWebhookConfigRequiresURL Webhook 地址必须是合法的 http/https 地址。
func TestParseWebhookConfigRequiresURL(t *testing.T) {
	if _, err := ParseWebhookConfig(map[string]any{}); err == nil {
		t.Fatal("缺少 url 时应当报错")
	}
	if _, err := ParseWebhookConfig(map[string]any{"url": "ftp://example.com"}); err == nil {
		t.Fatal("非 http/https 地址应当报错")
	}
	config, err := ParseWebhookConfig(map[string]any{"url": "HTTP://example.com/hook"})
	if err != nil {
		t.Fatalf("解析配置返回错误：%v", err)
	}
	if config.Method != "POST" {
		t.Errorf("method = %q，期望 POST", config.Method)
	}
}

// TestParseEmailConfigRequiresFields 邮件配置缺少必填项时报错。
func TestParseEmailConfigRequiresFields(t *testing.T) {
	_, err := ParseEmailConfig(map[string]any{"host": "smtp.example.com"})
	if err == nil {
		t.Fatal("缺少 from/to 时应当报错")
	}
	if !strings.Contains(err.Error(), "邮件渠道配置不完整：需要 host、from、to") {
		t.Errorf("错误信息 = %q，未包含期望文案", err.Error())
	}

	config, err := ParseEmailConfig(map[string]any{
		"host": "smtp.example.com",
		"from": "a@example.com",
		"to":   []any{"b@example.com"},
	})
	if err != nil {
		t.Fatalf("解析配置返回错误：%v", err)
	}
	if config.Port != 465 {
		t.Errorf("port = %d，期望 465", config.Port)
	}
	if !config.Secure {
		t.Error("port 为 465 时 secure 应当为 true")
	}
}

// ---- 邮件渠道用例：起一个最小 SMTP 服务端验证认证与投递 ----

// smtpRecord 一次 SMTP 会话的记录副本。
type smtpRecord struct {
	authMech    string
	authPayload []string
	mailFrom    string
	rcptTo      []string
	data        string
	commands    []string
}

// fakeSMTPSession 记录一次 SMTP 会话里客户端发来的内容。
type fakeSMTPSession struct {
	mu          sync.Mutex
	authMech    string
	authPayload []string
	mailFrom    string
	rcptTo      []string
	data        string
	commands    []string
}

// snapshot 取出当前会话记录的副本。
func (s *fakeSMTPSession) snapshot() smtpRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return smtpRecord{
		authMech:    s.authMech,
		authPayload: append([]string(nil), s.authPayload...),
		mailFrom:    s.mailFrom,
		rcptTo:      append([]string(nil), s.rcptTo...),
		data:        s.data,
		commands:    append([]string(nil), s.commands...),
	}
}

// record 追加一条收到的命令行。
func (s *fakeSMTPSession) record(command string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = append(s.commands, command)
}

// startFakeSMTP 起一个最小 SMTP 服务端。
//
// mechanisms 是 EHLO 时广告的认证方式（如 "AUTH PLAIN LOGIN"）。
// 服务端只跑一次会话，收到 QUIT 后把记录写进 channel。
func startFakeSMTP(t *testing.T, mechanisms string) (string, int, <-chan smtpRecord, *fakeSMTPSession) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败：%v", err)
	}
	records := make(chan smtpRecord, 1)
	session := &fakeSMTPSession{}

	go func() {
		defer listener.Close()
		// 无论怎么结束都把会话记录交出去，方便断言失败时排查
		defer func() {
			select {
			case records <- session.snapshot():
			default:
			}
		}()
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		conn.Write([]byte("220 fake ESMTP ready\r\n"))
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			session.record(line)
			upper := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(upper, "EHLO"):
				conn.Write([]byte("250-fake greets you\r\n250 " + mechanisms + "\r\n"))
			case strings.HasPrefix(upper, "HELO"):
				conn.Write([]byte("250 fake\r\n"))
			case strings.HasPrefix(upper, "AUTH "):
				fields := strings.Fields(line)
				session.mu.Lock()
				session.authMech = fields[1]
				session.mu.Unlock()
				if len(fields) > 2 {
					// 带初始响应（PLAIN）：直接认证成功
					session.mu.Lock()
					session.authPayload = append(session.authPayload, fields[2])
					session.mu.Unlock()
					conn.Write([]byte("235 2.7.0 Authentication successful\r\n"))
					continue
				}
				// LOGIN：先问用户名，再问密码
				conn.Write([]byte("334 VXNlcm5hbWU6\r\n"))
				user, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				session.mu.Lock()
				session.authPayload = append(session.authPayload, strings.TrimSpace(user))
				session.mu.Unlock()
				conn.Write([]byte("334 UGFzc3dvcmQ6\r\n"))
				pass, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				session.mu.Lock()
				session.authPayload = append(session.authPayload, strings.TrimSpace(pass))
				session.mu.Unlock()
				conn.Write([]byte("235 2.7.0 Authentication successful\r\n"))
			case strings.HasPrefix(upper, "MAIL FROM:"):
				session.mu.Lock()
				session.mailFrom = strings.Trim(strings.TrimPrefix(line, "MAIL FROM:"), "<>")
				session.mu.Unlock()
				conn.Write([]byte("250 2.1.0 Ok\r\n"))
			case strings.HasPrefix(upper, "RCPT TO:"):
				session.mu.Lock()
				session.rcptTo = append(session.rcptTo, strings.Trim(strings.TrimPrefix(line, "RCPT TO:"), "<>"))
				session.mu.Unlock()
				conn.Write([]byte("250 2.1.5 Ok\r\n"))
			case upper == "DATA":
				conn.Write([]byte("354 End data with <CR><LF>.<CR><LF>\r\n"))
				var body strings.Builder
				for {
					dataLine, err := reader.ReadString('\n')
					if err != nil {
						break
					}
					if strings.TrimRight(dataLine, "\r\n") == "." {
						break
					}
					body.WriteString(dataLine)
				}
				session.mu.Lock()
				session.data = body.String()
				session.mu.Unlock()
				conn.Write([]byte("250 2.0.0 Ok: queued\r\n"))
			case upper == "QUIT":
				conn.Write([]byte("221 2.0.0 Bye\r\n"))
				return
			default:
				conn.Write([]byte("250 2.0.0 Ok\r\n"))
			}
		}
	}()

	host, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("解析监听地址失败：%v", err)
	}
	port := 0
	for _, char := range portText {
		port = port*10 + int(char-'0')
	}
	return host, port, records, session
}

// waitRecord 等待 SMTP 会话记录。
func waitRecord(t *testing.T, records <-chan smtpRecord, session *fakeSMTPSession) smtpRecord {
	t.Helper()
	select {
	case record := <-records:
		return record
	case <-time.After(3 * time.Second):
		t.Fatalf("等待 SMTP 会话记录超时，收到的命令：%v", session.snapshot().commands)
		return smtpRecord{}
	}
}

// extractHeader 从邮件原文里取出一个头字段的值。
func extractHeader(data string, name string) string {
	prefix := name + ": "
	for _, line := range strings.Split(data, "\r\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimPrefix(line, prefix)
		}
	}
	return ""
}

// TestSendEmailPlainAuth 明文连接下用 PLAIN 认证投递邮件。
func TestSendEmailPlainAuth(t *testing.T) {
	host, port, records, session := startFakeSMTP(t, "AUTH PLAIN LOGIN")

	config := EmailConfig{
		Host:   host,
		Port:   port,
		Secure: false,
		User:   "user@example.com",
		Pass:   "secret",
		From:   "monitor@example.com",
		To:     []string{"ops@example.com"},
	}
	if err := SendEmail(config, testPayload(), 5000); err != nil {
		t.Fatalf("SendEmail 返回错误：%v", err)
	}

	record := waitRecord(t, records, session)
	if record.authMech != "PLAIN" {
		t.Errorf("认证机制 = %q，期望 PLAIN", record.authMech)
	}
	if len(record.authPayload) != 1 {
		t.Fatalf("认证负载数量 = %d，期望 1", len(record.authPayload))
	}
	decoded, err := base64.StdEncoding.DecodeString(record.authPayload[0])
	if err != nil {
		t.Fatalf("解码认证负载失败：%v", err)
	}
	if string(decoded) != "\x00user@example.com\x00secret" {
		t.Errorf("认证负载 = %q，期望 \\x00user@example.com\\x00secret", decoded)
	}
	if record.mailFrom != "monitor@example.com" {
		t.Errorf("发件人 = %q，期望 monitor@example.com", record.mailFrom)
	}
	if len(record.rcptTo) != 1 || record.rcptTo[0] != "ops@example.com" {
		t.Errorf("收件人 = %v，期望 [ops@example.com]", record.rcptTo)
	}
	if !strings.Contains(record.data, "Content-Type: text/plain; charset=UTF-8") {
		t.Errorf("邮件缺少 text/plain 头：%q", record.data)
	}

	subject, err := (&mime.WordDecoder{}).DecodeHeader(extractHeader(record.data, "Subject"))
	if err != nil {
		t.Fatalf("解码主题失败：%v", err)
	}
	if subject != "[证书监控][WARNING] 官网主站 证书状态变更为即将过期" {
		t.Errorf("主题 = %q", subject)
	}
	for _, want := range []string{
		"监控目标：官网主站 (www.example.com:443)",
		"当前状态：expiring_soon",
		"证书到期：2027-01-24T02:32:55.000Z",
		"剩余天数：30",
		"指纹(SHA-256)：CA:56:88:C5",
		"事件编号：#12",
		"发生时间：2026-12-25T02:30:00.000Z",
	} {
		if !strings.Contains(record.data, want) {
			t.Errorf("邮件正文缺少 %q：%q", want, record.data)
		}
	}
}

// TestSendEmailLoginAuth 服务器只支持 LOGIN 时走 LOGIN 流程。
func TestSendEmailLoginAuth(t *testing.T) {
	host, port, records, session := startFakeSMTP(t, "AUTH LOGIN")

	config := EmailConfig{
		Host:   host,
		Port:   port,
		Secure: false,
		User:   "user@example.com",
		Pass:   "secret",
		From:   "monitor@example.com",
		To:     []string{"ops@example.com"},
	}
	if err := SendEmail(config, testPayload(), 5000); err != nil {
		t.Fatalf("SendEmail 返回错误：%v", err)
	}

	record := waitRecord(t, records, session)
	if record.authMech != "LOGIN" {
		t.Errorf("认证机制 = %q，期望 LOGIN", record.authMech)
	}
	if len(record.authPayload) != 2 {
		t.Fatalf("认证负载数量 = %d，期望 2", len(record.authPayload))
	}
	user, err := base64.StdEncoding.DecodeString(record.authPayload[0])
	if err != nil {
		t.Fatalf("解码用户名失败：%v", err)
	}
	pass, err := base64.StdEncoding.DecodeString(record.authPayload[1])
	if err != nil {
		t.Fatalf("解码密码失败：%v", err)
	}
	if string(user) != "user@example.com" || string(pass) != "secret" {
		t.Errorf("认证负载 = %q / %q", user, pass)
	}
}

// TestSendEmailWithoutAuth 没填用户名密码时不发起认证。
func TestSendEmailWithoutAuth(t *testing.T) {
	host, port, records, session := startFakeSMTP(t, "AUTH PLAIN LOGIN")

	config := EmailConfig{
		Host: host,
		Port: port,
		From: "monitor@example.com",
		To:   []string{"ops@example.com"},
	}
	if err := SendEmail(config, testPayload(), 5000); err != nil {
		t.Fatalf("SendEmail 返回错误：%v", err)
	}

	record := waitRecord(t, records, session)
	if record.authMech != "" {
		t.Errorf("不该发起认证，实际机制 = %q", record.authMech)
	}
	if !strings.Contains(record.data, "监控目标：官网主站") {
		t.Errorf("邮件正文不完整：%q", record.data)
	}
}

// TestBuildEmailBodyOmitsUnknownFields 未知字段不占行，剩余天数为 0 时仍要显示。
func TestBuildEmailBodyOmitsUnknownFields(t *testing.T) {
	payload := testPayload()
	payload.ExpiresAt = nil
	payload.Fingerprint256 = nil
	zero := float64(0)
	payload.DaysRemaining = &zero

	body := buildEmailBody(payload)
	for _, unwanted := range []string{"证书到期：", "指纹(SHA-256)："} {
		if strings.Contains(body, unwanted) {
			t.Errorf("正文不该出现 %q：%q", unwanted, body)
		}
	}
	if !strings.Contains(body, "剩余天数：0") {
		t.Errorf("正文缺少 剩余天数：0：%q", body)
	}
}
