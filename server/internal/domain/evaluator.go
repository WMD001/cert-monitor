package domain

import (
	"math"
	"sort"
	"strconv"
	"time"
)

// ChainInfo 证书链验证结论。
type ChainInfo struct {
	// Length 验证路径上的证书数量
	Length int `json:"length"`
	// SelfSigned 叶子证书是否自签名
	SelfSigned bool `json:"selfSigned"`
	// Trusted 链能否回溯到系统信任库
	Trusted bool `json:"trusted"`
	// HostnameMatches 证书是否覆盖当前监控的域名
	HostnameMatches bool `json:"hostnameMatches"`
	// Subjects 链上每张证书的主体，按叶子→根顺序
	Subjects []string `json:"subjects"`
	// Issuers 链上每张证书的颁发者，按叶子→根顺序
	Issuers []string `json:"issuers"`
	// Errors 验证过程中的问题描述
	Errors []string `json:"errors"`
}

// CertificateSnapshot 一次 TLS 握手拿到的证书快照。
type CertificateSnapshot struct {
	Subject            string    `json:"subject"`
	SubjectAltName     []string  `json:"subjectAltName"`
	Issuer             string    `json:"issuer"`
	SerialNumber       string    `json:"serialNumber"`
	ValidFrom          string    `json:"validFrom"`
	ValidTo            string    `json:"validTo"`
	ExpiresAt          string    `json:"expiresAt"`
	Fingerprint256     string    `json:"fingerprint256"`
	KeyAlgorithm       string    `json:"keyAlgorithm"`
	KeySize            *int      `json:"keySize"`
	SignatureAlgorithm *string   `json:"signatureAlgorithm"`
	Protocol           *string   `json:"protocol"`
	Cipher             *string   `json:"cipher"`
	Chain              ChainInfo `json:"chain"`
}

// EvaluationInput 一次检测的输入。
type EvaluationInput struct {
	// Snapshot 证书快照，nil 表示握手失败
	Snapshot *CertificateSnapshot
	// Error 握手失败时的错误描述
	Error string
	// Thresholds 生效的到期预警档位（天）；为空则用默认的 30/15/7/3
	Thresholds []int
	// Now 判定基准时刻，零值表示取当前时间
	Now time.Time
}

// Evaluation 一次检测的结论。
type Evaluation struct {
	Status        MonitorStatus `json:"status"`
	Severity      Severity      `json:"severity"`
	DaysRemaining *float64      `json:"daysRemaining"`
	ExpiresAt     *string       `json:"expiresAt"`
	Tier          *int          `json:"tier"`
	Issues        []string      `json:"issues"`
}

// DefaultThresholds 默认的到期预警档位（天），从大到小。
var DefaultThresholds = []int{30, 15, 7, 3}

// ResolveTier 根据剩余天数判定命中的预警档位。
//
// 档位的含义是「剩余天数不超过这个数就进入该档」，
// 所以命中的应该是**最紧的那一档**（阈值最小且仍覆盖剩余天数）。
// 例：thresholds=[30,15,7,3]，剩余 29 天 -> 命中 30 档；剩余 12 天 -> 命中 15 档；
// 剩余 5 天 -> 命中 7 档；剩余 2 天 -> 命中 3 档。
//
// 回归说明：早期实现按降序取首个匹配，档位恒为 30，四级预警退化成一级。
func ResolveTier(daysRemaining float64, thresholds []int) *int {
	if len(thresholds) == 0 {
		thresholds = DefaultThresholds
	}
	sorted := make([]int, len(thresholds))
	copy(sorted, thresholds)
	sort.Ints(sorted)

	for _, threshold := range sorted {
		if daysRemaining <= float64(threshold) {
			value := threshold
			return &value
		}
	}
	return nil
}

// tierSeverity 档位对应的严重级别。
func tierSeverity(tier int) Severity {
	switch {
	case tier <= 3:
		return SeverityCritical
	case tier <= 7:
		return SeverityWarning
	case tier <= 15:
		return SeverityWarning
	default:
		return SeverityInfo
	}
}

// statusPriority 同级别状态之间的权重，越大越优先。
var statusPriority = map[MonitorStatus]int{
	StatusUnreachable:      6,
	StatusExpired:          5,
	StatusHostnameMismatch: 4,
	StatusExpiringSoon:     3,
	StatusUntrustedChain:   2,
	StatusHealthy:          1,
}

// Evaluate 把一次检测结果转成监控状态。
//
// 关键设计：多种问题可以同时存在（例如证书既不受信又将在 2 天后过期）。
// 这里不是简单取第一个命中的状态，而是收集所有候选项，再按「严重级别优先、同级按状态权重」选出主状态，
// 这样不会因为「链不受信」这种常驻问题而掩盖「马上要过期」这种紧急问题。
func Evaluate(input EvaluationInput) Evaluation {
	thresholds := input.Thresholds
	if len(thresholds) == 0 {
		thresholds = DefaultThresholds
	}
	now := input.Now
	if now.IsZero() {
		now = time.Now()
	}

	if input.Snapshot == nil {
		issue := input.Error
		if issue == "" {
			issue = "无法建立 TLS 连接或未获取到证书"
		}
		return Evaluation{
			Status:   StatusUnreachable,
			Severity: SeverityCritical,
			Issues:   []string{issue},
		}
	}

	snapshot := input.Snapshot

	expiresAt, parseErr := time.Parse(time.RFC3339Nano, snapshot.ExpiresAt)
	if parseErr != nil {
		issue := "证书到期时间无法解析：" + parseErr.Error()
		return Evaluation{
			Status:        StatusUnreachable,
			Severity:      SeverityCritical,
			Issues:        []string{issue},
			DaysRemaining: nil,
		}
	}

	msRemaining := expiresAt.Sub(now).Milliseconds()
	daysRemaining := math.Floor(float64(msRemaining) / 86_400_000)

	var tier *int
	if daysRemaining >= 0 {
		tier = ResolveTier(daysRemaining, thresholds)
	}

	issues := []string{}
	type candidate struct {
		status   MonitorStatus
		severity Severity
	}
	candidates := []candidate{}

	if daysRemaining < 0 {
		candidates = append(candidates, candidate{StatusExpired, SeverityCritical})
		issues = append(issues, "证书已于 "+snapshot.ExpiresAt+" 过期 "+
			trimFloat(math.Abs(daysRemaining))+" 天")
	} else if tier != nil {
		candidates = append(candidates, candidate{StatusExpiringSoon, tierSeverity(*tier)})
		issues = append(issues, "证书将在 "+trimFloat(daysRemaining)+" 天后到期（"+snapshot.ExpiresAt+"）")
	} else {
		candidates = append(candidates, candidate{StatusHealthy, SeverityInfo})
	}

	if !snapshot.Chain.Trusted {
		candidates = append(candidates, candidate{StatusUntrustedChain, SeverityWarning})
		if snapshot.Chain.SelfSigned {
			issues = append(issues, "证书为自签名证书，不受系统信任库认可")
		} else {
			issues = append(issues, "证书链无法回溯到受信任的根证书")
		}
	}

	if !snapshot.Chain.HostnameMatches {
		candidates = append(candidates, candidate{StatusHostnameMismatch, SeverityCritical})
		issues = append(issues, "证书的 SAN/CN 未包含当前监控的域名")
	}

	issues = append(issues, snapshot.Chain.Errors...)

	chosen := candidates[0]
	for _, current := range candidates[1:] {
		bestRank := SeverityRank[chosen.severity]
		currentRank := SeverityRank[current.severity]
		if currentRank > bestRank {
			chosen = current
			continue
		}
		if currentRank == bestRank && statusPriority[current.status] > statusPriority[chosen.status] {
			chosen = current
		}
	}

	days := daysRemaining
	expires := snapshot.ExpiresAt
	return Evaluation{
		Status:        chosen.status,
		Severity:      chosen.severity,
		DaysRemaining: &days,
		ExpiresAt:     &expires,
		Tier:          tier,
		Issues:        issues,
	}
}

// ManualEvaluationInput 手动到期提醒的判定输入。
type ManualEvaluationInput struct {
	// ExpiresAt 手动设置的到期时间（ISO 8601，UTC）
	ExpiresAt string
	// Thresholds 生效的到期预警档位（天）；为空则用默认的 30/15/7/3
	Thresholds []int
	// Now 判定基准时刻，零值表示取当前时间
	Now time.Time
}

// EvaluateManual 按手动设置的到期时间判定状态，不采集证书。
//
// 复用 ResolveTier 与 tierSeverity，因此手动到期项与证书探测项拥有完全一致的
// 档位推进语义（30 → 15 → 7 → 3 天逐级提醒）与严重级别。
func EvaluateManual(input ManualEvaluationInput) Evaluation {
	thresholds := input.Thresholds
	if len(thresholds) == 0 {
		thresholds = DefaultThresholds
	}
	now := input.Now
	if now.IsZero() {
		now = time.Now()
	}

	expiresAt, err := time.Parse(time.RFC3339Nano, input.ExpiresAt)
	if err != nil {
		issue := "到期时间无法解析：" + err.Error()
		return Evaluation{
			Status:   StatusUnreachable,
			Severity: SeverityCritical,
			Issues:   []string{issue},
		}
	}

	// 手动到期日按日历日比较（normalizeManualExpiry 已归一为当天 UTC 零点）：
	// 到期日当天算剩余 0 天，仍可命中最高紧急档位；次日才算过期 1 天。
	daysRemaining := float64(dayStartUTC(expiresAt).Sub(dayStartUTC(now)) / (24 * time.Hour))

	var tier *int
	if daysRemaining >= 0 {
		tier = ResolveTier(daysRemaining, thresholds)
	}

	status := StatusHealthy
	severity := SeverityInfo
	issues := []string{}
	switch {
	case daysRemaining < 0:
		status = StatusExpired
		severity = SeverityCritical
		issues = append(issues, "目标已于 "+input.ExpiresAt+" 过期 "+
			trimFloat(math.Abs(daysRemaining))+" 天")
	case tier != nil:
		status = StatusExpiringSoon
		severity = tierSeverity(*tier)
		if daysRemaining == 0 {
			issues = append(issues, "目标今天到期（"+input.ExpiresAt+"）")
		} else {
			issues = append(issues, "目标将在 "+trimFloat(daysRemaining)+" 天后到期（"+input.ExpiresAt+"）")
		}
	}

	days := daysRemaining
	expires := input.ExpiresAt
	return Evaluation{
		Status:        status,
		Severity:      severity,
		DaysRemaining: &days,
		ExpiresAt:     &expires,
		Tier:          tier,
		Issues:        issues,
	}
}

// dayStartUTC 返回给定时刻所在日历日的 UTC 零点。
func dayStartUTC(t time.Time) time.Time {
	utc := t.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
}

// trimFloat 把浮点数渲染成不带多余小数位的字符串（整数直接输出）。
//
// 剩余天数来自 math.Floor，恒为整数，这里保留浮点兜底以防调用方传入小数。
func trimFloat(value float64) string {
	if value == math.Trunc(value) {
		return strconv.FormatInt(int64(value), 10)
	}
	return strconv.FormatFloat(value, 'f', -1, 64)
}
