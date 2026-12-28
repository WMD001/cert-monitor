// Package domain 定义监控状态、严重级别等核心类型与判定规则。
package domain

// CheckType 监控目标的检测方式。
type CheckType string

// 两种检测方式：抓取 TLS 证书、按手动设置的到期时间提醒。
const (
	CheckTLS    CheckType = "tls"
	CheckManual CheckType = "manual"
)

// CheckTypes 全部检测方式。
var CheckTypes = []CheckType{CheckTLS, CheckManual}

// MonitorStatus 监控目标当前的状态。
type MonitorStatus string

// 六种真实状态。
const (
	StatusHealthy          MonitorStatus = "healthy"
	StatusExpiringSoon     MonitorStatus = "expiring_soon"
	StatusExpired          MonitorStatus = "expired"
	StatusUntrustedChain   MonitorStatus = "untrusted_chain"
	StatusHostnameMismatch MonitorStatus = "hostname_mismatch"
	StatusUnreachable      MonitorStatus = "unreachable"
)

// StatusUnchecked 表示从未检测过（仅用于统计口径，不落库）。
const StatusUnchecked MonitorStatus = "unchecked"

// MonitorStatuses 全部真实状态，顺序固定（Prometheus 标签与前端下拉框共用）。
var MonitorStatuses = []MonitorStatus{
	StatusHealthy,
	StatusExpiringSoon,
	StatusExpired,
	StatusUntrustedChain,
	StatusHostnameMismatch,
	StatusUnreachable,
}

// Severity 严重级别。
type Severity string

// 三种严重级别。
const (
	SeverityInfo     Severity = "info"
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

// Severities 全部严重级别。
var Severities = []Severity{SeverityInfo, SeverityWarning, SeverityCritical}

// SeverityUnchecked 表示从未检测过（仅用于统计口径）。
const SeverityUnchecked Severity = "unchecked"

// SeverityRank 严重级别的排序权重，数值越大越严重。
var SeverityRank = map[Severity]int{
	SeverityInfo:     0,
	SeverityWarning:  1,
	SeverityCritical: 2,
}

// EventType 事件类型。
type EventType string

// 全部事件类型。
const (
	EventStatusChanged      EventType = "status_changed"
	EventExpiryThreshold    EventType = "expiry_threshold"
	EventCertificateRenewed EventType = "certificate_renewed"
	EventRecovered          EventType = "recovered"
	EventMonitorCreated     EventType = "monitor_created"
	EventMonitorUpdated     EventType = "monitor_updated"
	EventMonitorDeleted     EventType = "monitor_deleted"
)

// EventTypes 全部事件类型。
var EventTypes = []EventType{
	EventStatusChanged,
	EventExpiryThreshold,
	EventCertificateRenewed,
	EventRecovered,
	EventMonitorCreated,
	EventMonitorUpdated,
	EventMonitorDeleted,
}

// ChannelType 通知渠道类型。
type ChannelType string

// 三种渠道类型。
const (
	ChannelEmail   ChannelType = "email"
	ChannelWebhook ChannelType = "webhook"
	ChannelWeCom   ChannelType = "wecom"
)

// ChannelTypes 全部渠道类型。
var ChannelTypes = []ChannelType{ChannelEmail, ChannelWebhook, ChannelWeCom}

// StatusLabels 状态的中文标签。
var StatusLabels = map[MonitorStatus]string{
	StatusHealthy:          "正常",
	StatusExpiringSoon:     "即将过期",
	StatusExpired:          "已过期",
	StatusUntrustedChain:   "证书链不受信",
	StatusHostnameMismatch: "域名不匹配",
	StatusUnreachable:      "无法连接",
}

// SeverityLabels 严重级别的中文标签。
var SeverityLabels = map[Severity]string{
	SeverityInfo:     "提示",
	SeverityWarning:  "警告",
	SeverityCritical: "严重",
}

// Monitor 监控目标。
//
// JSON 字段名与 TypeScript 版完全一致，前端无需改动。
// 字段顺序也刻意与原版的 SELECT * 列顺序一致（current_tier 是后加的列，排在最后）。
type Monitor struct {
	ID               int64          `json:"id"`
	Name             string         `json:"name"`
	Host             string         `json:"host"`
	Port             int            `json:"port"`
	SNI              *string        `json:"sni"`
	ResolveIP        *string        `json:"resolve_ip"`
	CheckType        string         `json:"check_type"`
	FrequencyMinutes int            `json:"frequency_minutes"`
	ThresholdDays    *int           `json:"threshold_days"`
	Enabled          int            `json:"enabled"`
	CurrentStatus    *MonitorStatus `json:"current_status"`
	CurrentSeverity  *Severity      `json:"current_severity"`
	CurrentExpiresAt *string        `json:"current_expires_at"`
	DaysRemaining    *float64       `json:"days_remaining"`
	Fingerprint256   *string        `json:"fingerprint256"`
	LastCheckedAt    *string        `json:"last_checked_at"`
	NextCheckAt      *string        `json:"next_check_at"`
	LastError        *string        `json:"last_error"`
	CreatedAt        string         `json:"created_at"`
	UpdatedAt        string         `json:"updated_at"`
	CurrentTier      *int           `json:"current_tier"`
	// ManualExpiresAt 仅在 check_type = manual 时有值，格式与 current_expires_at 一致（ISO UTC）。
	ManualExpiresAt *string `json:"manual_expires_at"`
}

// Certificate 一次证书采集记录。
//
// 字段顺序与原版的 SELECT * 列顺序一致（chain 是后加的列，排在最后）。
type Certificate struct {
	ID                 int64          `json:"id"`
	MonitorID          int64          `json:"monitor_id"`
	Fingerprint256     string         `json:"fingerprint256"`
	Subject            *string        `json:"subject"`
	Issuer             *string        `json:"issuer"`
	SerialNumber       *string        `json:"serial_number"`
	SAN                *string        `json:"san"`
	ValidFrom          *string        `json:"valid_from"`
	ValidTo            *string        `json:"valid_to"`
	DaysRemaining      *float64       `json:"days_remaining"`
	KeyAlgorithm       *string        `json:"key_algorithm"`
	KeySize            *int           `json:"key_size"`
	SignatureAlgorithm *string        `json:"signature_algorithm"`
	Protocol           *string        `json:"protocol"`
	ChainLength        *int           `json:"chain_length"`
	SelfSigned         *int           `json:"self_signed"`
	ChainTrusted       *int           `json:"chain_trusted"`
	HostnameMatches    *int           `json:"hostname_matches"`
	Status             *MonitorStatus `json:"status"`
	Severity           *Severity      `json:"severity"`
	Error              *string        `json:"error"`
	FetchedAt          string         `json:"fetched_at"`
	Chain              *string        `json:"chain"`
}

// Event 告警事件。
type Event struct {
	ID             int64          `json:"id"`
	MonitorID      int64          `json:"monitor_id"`
	Type           EventType      `json:"type"`
	FromStatus     *MonitorStatus `json:"from_status"`
	ToStatus       *MonitorStatus `json:"to_status"`
	Severity       Severity       `json:"severity"`
	Title          string         `json:"title"`
	Message        *string        `json:"message"`
	Fingerprint256 *string        `json:"fingerprint256"`
	ExpiresAt      *string        `json:"expires_at"`
	DaysRemaining  *float64       `json:"days_remaining"`
	AcknowledgedAt *string        `json:"acknowledged_at"`
	NotifiedAt     *string        `json:"notified_at"`
	CreatedAt      string         `json:"created_at"`
	MonitorName    *string        `json:"monitor_name"`
	MonitorHost    *string        `json:"monitor_host"`
	MonitorPort    *int           `json:"monitor_port"`
}

// Channel 通知渠道记录。
type Channel struct {
	ID          int64       `json:"id"`
	Name        string      `json:"name"`
	Type        ChannelType `json:"type"`
	Config      string      `json:"config"`
	Enabled     int         `json:"enabled"`
	MinSeverity Severity    `json:"min_severity"`
	CreatedAt   string      `json:"created_at"`
	UpdatedAt   string      `json:"updated_at"`
}
