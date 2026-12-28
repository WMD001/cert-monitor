package notifier

import (
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// defaultEmailTimeoutMs 邮件渠道的默认超时（毫秒）。
//
// nodemailer 默认的 connectionTimeout 是 120 秒，
// SMTP 服务卡住时会长时间占住派发流程，这里统一收紧到 15 秒。
const defaultEmailTimeoutMs = 15_000

// EmailConfig 邮件渠道配置。
type EmailConfig struct {
	// Host SMTP 服务器地址
	Host string
	// Port SMTP 服务器端口
	Port int
	// Secure 是否使用隐式 TLS（465 端口）
	Secure bool
	// User 认证用户名，与 Pass 同时非空才发起认证
	User string
	// Pass 认证密码
	Pass string
	// From 发件人地址
	From string
	// To 收件人地址列表
	To []string
}

// ParseEmailConfig 解析邮件渠道配置。
//
// raw 是 JSON 反序列化出来的 map，数字都是 float64，
// 字段缺失与类型不对一律按"没配"处理。
func ParseEmailConfig(raw map[string]any) (EmailConfig, error) {
	host := configString(raw, "host")
	from := configString(raw, "from")
	to, ok := configStringList(raw, "to")
	if host == "" || from == "" || !ok || len(to) == 0 {
		return EmailConfig{}, errors.New("邮件渠道配置不完整：需要 host、from、to")
	}

	port, ok := configInt(raw, "port")
	if !ok {
		port = 465
	}
	// secure 没配时按端口猜：465 是隐式 TLS，其余端口先明文再按需 STARTTLS。
	secure, ok := configBool(raw, "secure")
	if !ok {
		secure = port == 465
	}

	return EmailConfig{
		Host:   host,
		Port:   port,
		Secure: secure,
		User:   configString(raw, "user"),
		Pass:   configString(raw, "pass"),
		From:   from,
		To:     to,
	}, nil
}

// SendEmail 通过 SMTP 投递通知邮件。
//
// timeoutMs 是整个会话（连接、握手、收发）的总超时，传 0 表示用默认的 15 秒。
func SendEmail(cfg EmailConfig, payload Payload, timeoutMs int) error {
	if timeoutMs <= 0 {
		timeoutMs = defaultEmailTimeoutMs
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond

	address := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.Dial("tcp", address)
	if err != nil {
		return fmt.Errorf("连接 SMTP 服务器失败：%w", err)
	}
	// 整个会话共用一个截止时间：服务器不回话时不会一直挂着。
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		conn.Close()
		return fmt.Errorf("设置 SMTP 超时失败：%w", err)
	}
	defer conn.Close()

	client, err := newSMTPClient(conn, cfg)
	if err != nil {
		return err
	}
	// 用完即关，避免连接一直挂着
	defer client.Close()

	// 用户名与密码都填了才认证
	if cfg.User != "" && cfg.Pass != "" {
		auth, err := smtpAuth(client, cfg)
		if err != nil {
			return err
		}
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP 认证失败：%w", err)
		}
	}

	if err := client.Mail(mailbox(cfg.From)); err != nil {
		return fmt.Errorf("SMTP 拒绝发件人失败：%w", err)
	}
	for _, recipient := range cfg.To {
		if err := client.Rcpt(mailbox(recipient)); err != nil {
			return fmt.Errorf("SMTP 拒绝收件人失败：%w", err)
		}
	}

	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP 写入邮件失败：%w", err)
	}
	if _, err := writer.Write([]byte(buildMessage(cfg, payload))); err != nil {
		writer.Close()
		return fmt.Errorf("SMTP 写入邮件失败：%w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("SMTP 发送邮件失败：%w", err)
	}
	return nil
}

// newSMTPClient 建立 SMTP 会话。
//
// secure 为真时走隐式 TLS（465 端口）：先握手再读 SMTP 欢迎语；
// 否则明文连接，若服务器广告 STARTTLS 就升级成 TLS 再重新 EHLO。
func newSMTPClient(conn net.Conn, cfg EmailConfig) (*smtp.Client, error) {
	if cfg.Secure {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: cfg.Host})
		if err := tlsConn.Handshake(); err != nil {
			return nil, fmt.Errorf("SMTP TLS 握手失败：%w", err)
		}
		client, err := smtp.NewClient(tlsConn, cfg.Host)
		if err != nil {
			return nil, fmt.Errorf("SMTP 会话建立失败：%w", err)
		}
		return client, nil
	}

	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return nil, fmt.Errorf("SMTP 会话建立失败：%w", err)
	}
	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: cfg.Host}); err != nil {
			return nil, fmt.Errorf("SMTP STARTTLS 升级失败：%w", err)
		}
	}
	return client, nil
}

// smtpAuth 按服务器广告的认证机制挑一个实现。
//
// 不能直接用 smtp.PlainAuth：它在非 TLS 且非 localhost 的连接上会拒绝发送凭据
// （报 "unencrypted connection"），而 nodemailer 允许普通 25 端口明文认证。
// 所以这里自己实现 PLAIN 与 LOGIN。
func smtpAuth(client *smtp.Client, cfg EmailConfig) (smtp.Auth, error) {
	ok, mechanisms := client.Extension("AUTH")
	if !ok {
		return nil, errors.New("SMTP 服务器不支持 AUTH 认证")
	}
	supported := strings.Fields(strings.ToUpper(mechanisms))
	if containsString(supported, "PLAIN") {
		return &plainAuth{response: []byte("\x00" + cfg.User + "\x00" + cfg.Pass)}, nil
	}
	if containsString(supported, "LOGIN") {
		return &loginAuth{user: cfg.User, pass: cfg.Pass}, nil
	}
	return nil, fmt.Errorf("SMTP 服务器不支持可用的认证方式：%s", mechanisms)
}

// plainAuth 实现 PLAIN 认证（RFC 4616）。
type plainAuth struct {
	response []byte
}

// Start 返回认证机制与初始响应。
func (a *plainAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	return "PLAIN", a.response, nil
}

// Next 响应服务器的挑战；more 为 false 表示认证已经通过。
func (a *plainAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	return a.response, nil
}

// loginAuth 实现 LOGIN 认证：服务器先问用户名，再问密码。
type loginAuth struct {
	user string
	pass string
	step int
}

// Start 返回认证机制，不带初始响应。
func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", nil, nil
}

// Next 按服务器的问话顺序依次给出用户名与密码。
func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch a.step {
	case 0:
		a.step++
		return []byte(a.user), nil
	case 1:
		a.step++
		return []byte(a.pass), nil
	default:
		return nil, nil
	}
}

// buildMessage 组装 MIME 邮件内容。
//
// 头部用 CRLF 换行：SMTP 协议要求行结束符是 CRLF，
// 正文保持 UTF-8 原样，服务器按 Content-Type 解释。
func buildMessage(cfg EmailConfig, payload Payload) string {
	subject := fmt.Sprintf("[证书监控][%s] %s", strings.ToUpper(string(payload.Severity)), payload.Title)
	headers := []string{
		"From: " + sanitizeHeader(cfg.From),
		"To: " + sanitizeHeader(strings.Join(cfg.To, ", ")),
		"Subject: " + mime.QEncoding.Encode("UTF-8", subject),
		"Date: " + time.Now().Format(time.RFC1123Z),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"Content-Transfer-Encoding: 8bit",
	}
	return strings.Join(headers, "\r\n") + "\r\n\r\n" + buildEmailBody(payload) + "\r\n"
}

// buildEmailBody 拼邮件正文。
//
// TypeScript 版这几行是用三目运算拼的（缺值时那一行会留成空串），
// 这里改成整行不输出，免得正文里出现一串没有内容的空行。
// 剩余天数只在"未知"时省略，为 0 仍然要显示。
func buildEmailBody(payload Payload) string {
	lines := []string{
		payload.Message,
		"",
		fmt.Sprintf("监控目标：%s (%s:%d)", payload.MonitorName, payload.Host, payload.Port),
		fmt.Sprintf("当前状态：%s", payload.Status),
	}
	if expiresAt := optionalString(payload.ExpiresAt); expiresAt != "" {
		lines = append(lines, "证书到期："+expiresAt)
	}
	if payload.DaysRemaining != nil {
		lines = append(lines, "剩余天数："+optionalDays(payload.DaysRemaining))
	}
	if fingerprint := optionalString(payload.Fingerprint256); fingerprint != "" {
		lines = append(lines, "指纹(SHA-256)："+fingerprint)
	}
	lines = append(lines,
		fmt.Sprintf("事件编号：#%d", payload.EventID),
		"发生时间："+payload.OccurredAt,
	)
	return strings.Join(lines, "\n")
}

// mailbox 从可能带显示名的地址里取出裸邮箱地址。
//
// SMTP 的 MAIL FROM / RCPT TO 只接受裸地址，
// 配置里的「证书监控 <a@b.com>」需要先剥掉显示名。
func mailbox(address string) string {
	trimmed := strings.TrimSpace(address)
	if start := strings.LastIndex(trimmed, "<"); start >= 0 {
		if end := strings.LastIndex(trimmed, ">"); end > start {
			return strings.TrimSpace(trimmed[start+1 : end])
		}
	}
	return trimmed
}

// sanitizeHeader 去掉头字段里的换行，防止配置内容注入出额外的邮件头。
func sanitizeHeader(value string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(value)
}

// containsString 判断列表里是否含有目标项。
func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
