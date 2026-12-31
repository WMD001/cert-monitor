// Package service 负责「对单个监控项执行一次检测」的完整业务流程：
// 采集 → 评估 → 落库 → 产生事件 → 通知派发。
package service

import (
	"encoding/json"
	"math/rand"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/collector"
	"github.com/WMD001/cert-monitor/server/internal/config"
	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/logging"
	"github.com/WMD001/cert-monitor/server/internal/notifier"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

// NotificationSummary 通知派发的结果摘要。
type NotificationSummary struct {
	Sent   int `json:"sent"`
	Failed int `json:"failed"`
}

// CheckOutcome 一次检测的结论。
//
// 注意这里的字段名是 camelCase（与监控项的 snake_case 不同），
// 前端按原样消费，不能改名。
type CheckOutcome struct {
	MonitorID      int64                `json:"monitorId"`
	Status         domain.MonitorStatus `json:"status"`
	Severity       domain.Severity      `json:"severity"`
	DaysRemaining  *float64             `json:"daysRemaining"`
	Tier           *int                 `json:"tier"`
	Issues         []string             `json:"issues"`
	Error          *string              `json:"error"`
	Fingerprint256 *string              `json:"fingerprint256"`
	ExpiresAt      *string              `json:"expiresAt"`
	EventID        *int64               `json:"eventId"`
	Notification   *NotificationSummary `json:"notification"`
}

// Service 检测服务。
type Service struct {
	db  *store.DB
	cfg *config.Config

	// 批量检测任务（进程内内存态，重启后清理）
	jobMu      sync.Mutex
	jobs       map[string]*CheckJob
	jobOrder   []string
	jobSeq     uint64
	closedCh   chan struct{}
	closedOnce sync.Once
}

// New 构造检测服务。
func New(db *store.DB, cfg *config.Config) *Service {
	return &Service{
		db:       db,
		cfg:      cfg,
		jobs:     map[string]*CheckJob{},
		closedCh: make(chan struct{}),
	}
}

// Close 关闭服务：尚未开始的批量检测任务会被跳过，避免退出时继续发起网络探测。
func (s *Service) Close() {
	s.closedOnce.Do(func() {
		close(s.closedCh)
	})
}

// EffectiveThresholds 计算生效的到期预警档位。
//
// 若监控项自定义了 threshold_days，则以它作为最高档，并保留默认档位中更紧急的几档，
// 这样「提前 60 天开始提醒」不会导致 7 天/3 天的临界提醒消失。
func (s *Service) EffectiveThresholds(monitor domain.Monitor) []int {
	base := append([]int{}, s.cfg.Defaults.Thresholds...)
	if monitor.ThresholdDays == nil {
		return base
	}

	custom := *monitor.ThresholdDays
	extras := []int{}
	for _, threshold := range base {
		if threshold < custom {
			extras = append(extras, threshold)
		}
	}

	result := append([]int{custom}, extras...)
	sort.Sort(sort.Reverse(sort.IntSlice(result)))
	return result
}

// ComputeNextCheckAt 计算下次检测时间。
//
// 越接近过期，检测越频繁（3 天内每小时，7 天内每 6 小时）；
// 叠加随机抖动，避免所有目标在同一秒集中检测。
func (s *Service) ComputeNextCheckAt(monitor domain.Monitor, daysRemaining *float64) string {
	minutes := monitor.FrequencyMinutes
	if daysRemaining != nil {
		switch {
		case *daysRemaining < 0 || *daysRemaining <= 3:
			minutes = minInt(minutes, 60)
		case *daysRemaining <= 7:
			minutes = minInt(minutes, 360)
		}
	}

	baseMs := int64(minutes) * 60_000
	jitterMs := int64(0)
	span := int64(float64(baseMs) * s.cfg.Scheduler.JitterRatio)
	if span > 0 {
		jitterMs = rand.Int63n(span)
	}

	next := time.Now().UTC().Add(time.Duration(baseMs+jitterMs) * time.Millisecond)
	return next.Format(store.ISOLayout)
}

// buildEventText 生成事件的标题与正文。
func buildEventText(monitor domain.Monitor, evaluation domain.Evaluation, eventType domain.EventType) (string, string) {
	detail := "无附加问题"
	if len(evaluation.Issues) > 0 {
		detail = joinWith(evaluation.Issues, "；")
	}
	statusLabel := domain.StatusLabels[evaluation.Status]
	isManual := monitor.CheckType == string(domain.CheckManual)
	subject := "证书"
	if isManual {
		subject = "资产"
	}

	switch eventType {
	case domain.EventRecovered:
		if isManual {
			return monitor.Name + " 到期状态已恢复",
				"状态从异常恢复为“" + statusLabel + "”。" + detail
		}
		return monitor.Name + " 证书状态已恢复",
			"状态从异常恢复为“" + statusLabel + "”。" + detail
	case domain.EventExpiryThreshold:
		tier := 0
		if evaluation.Tier != nil {
			tier = *evaluation.Tier
		}
		days := 0.0
		if evaluation.DaysRemaining != nil {
			days = *evaluation.DaysRemaining
		}
		expiresAt := "未知"
		if evaluation.ExpiresAt != nil {
			expiresAt = *evaluation.ExpiresAt
		}
		return monitor.Name + " 进入 " + itoa(tier) + " 天到期预警",
			subject + "剩余 " + formatNumber(days) + " 天，到期时间 " + expiresAt + "。" + detail
	case domain.EventCertificateRenewed:
		days := 0.0
		if evaluation.DaysRemaining != nil {
			days = *evaluation.DaysRemaining
		}
		expiresAt := "未知"
		if evaluation.ExpiresAt != nil {
			expiresAt = *evaluation.ExpiresAt
		}
		return monitor.Name + " 证书已更新",
			"检测到新的证书指纹，当前剩余 " + formatNumber(days) + " 天，到期时间 " + expiresAt + "。"
	default:
		if isManual {
			return monitor.Name + " 到期状态变更为" + statusLabel,
				"判定结论：" + detail
		}
		return monitor.Name + " 证书状态变更为" + statusLabel,
			"检测结论：" + detail
	}
}

// CheckMonitor 对单个监控项执行一次检测。
func (s *Service) CheckMonitor(monitor domain.Monitor) (CheckOutcome, error) {
	thresholds := s.EffectiveThresholds(monitor)

	var collected collector.Result
	var evaluation domain.Evaluation
	isManual := monitor.CheckType == string(domain.CheckManual)
	if isManual {
		// 手动到期项不需要 TLS 握手，直接按设置的到期日计算状态与预警档位。
		expiresAt := ""
		if monitor.ManualExpiresAt != nil {
			expiresAt = *monitor.ManualExpiresAt
		}
		evaluation = domain.EvaluateManual(domain.ManualEvaluationInput{
			ExpiresAt:  expiresAt,
			Thresholds: thresholds,
		})
		collected = collector.Result{OK: true}
	} else {
		collected = collector.CollectCertificate(collector.Target{
			Host:      monitor.Host,
			Port:      monitor.Port,
			SNI:       stringOrEmpty(monitor.SNI),
			ResolveIP: stringOrEmpty(monitor.ResolveIP),
		}, s.cfg.Scheduler.TimeoutMs, s.cfg.Security.AllowPrivateTargets)

		evaluation = domain.Evaluate(domain.EvaluationInput{
			Snapshot:   collected.Snapshot,
			Error:      collected.Error,
			Thresholds: thresholds,
		})
	}

	checkedAt := store.NowISO()
	nextCheckAt := s.ComputeNextCheckAt(monitor, evaluation.DaysRemaining)

	var fingerprint *string
	var expiresAt *string
	if collected.OK && collected.Snapshot != nil {
		value := collected.Snapshot.Fingerprint256
		fingerprint = &value
		expiresValue := collected.Snapshot.ExpiresAt
		expiresAt = &expiresValue
	} else if isManual {
		expiresAt = evaluation.ExpiresAt
	}

	if collected.OK && collected.Snapshot != nil {
		snapshot := collected.Snapshot
		if err := s.insertCertificate(monitor.ID, snapshot, evaluation); err != nil {
			return CheckOutcome{}, err
		}
	}

	previousStatus := monitor.CurrentStatus
	previousTier := monitor.CurrentTier
	previousFingerprint := monitor.Fingerprint256

	fingerprintChanged := collected.OK && previousFingerprint != nil && fingerprint != nil &&
		*fingerprint != *previousFingerprint

	var eventType domain.EventType
	hasEvent := false
	if collected.OK {
		switch {
		case previousStatus == nil:
			// 首次检测只在异常时记录，避免批量导入时刷屏
			if evaluation.Status != domain.StatusHealthy {
				eventType = domain.EventStatusChanged
				hasEvent = true
			}
		case *previousStatus != evaluation.Status:
			eventType = domain.EventStatusChanged
			hasEvent = true
			if evaluation.Status == domain.StatusHealthy {
				eventType = domain.EventRecovered
			}
		case evaluation.Tier != nil && previousTier != nil && *evaluation.Tier < *previousTier:
			// 档位推进：30 天 -> 15 天 -> 7 天，逐级提醒
			eventType = domain.EventExpiryThreshold
			hasEvent = true
		case fingerprintChanged:
			eventType = domain.EventCertificateRenewed
			hasEvent = true
		}
	}

	lastError := (*string)(nil)
	if !collected.OK {
		value := collected.Error
		lastError = &value
	}

	savedFingerprint := fingerprint
	if savedFingerprint == nil {
		savedFingerprint = previousFingerprint
	}

	if err := store.SaveCheckResult(s.db, monitor.ID, store.CheckResultFields{
		CurrentStatus:    evaluation.Status,
		CurrentSeverity:  evaluation.Severity,
		CurrentTier:      evaluation.Tier,
		CurrentExpiresAt: expiresAt,
		DaysRemaining:    evaluation.DaysRemaining,
		Fingerprint256:   savedFingerprint,
		LastCheckedAt:    checkedAt,
		NextCheckAt:      nextCheckAt,
		LastError:        lastError,
	}); err != nil {
		return CheckOutcome{}, err
	}

	var eventID *int64
	var notification *NotificationSummary

	if hasEvent {
		title, message := buildEventText(monitor, evaluation, eventType)

		inserted, err := store.InsertEvent(s.db, store.EventInput{
			MonitorID:      monitor.ID,
			Type:           eventType,
			FromStatus:     previousStatus,
			ToStatus:       &evaluation.Status,
			Severity:       evaluation.Severity,
			Title:          title,
			Message:        &message,
			Fingerprint256: fingerprint,
			ExpiresAt:      expiresAt,
			DaysRemaining:  evaluation.DaysRemaining,
		})
		if err != nil {
			return CheckOutcome{}, err
		}
		eventID = &inserted

		dispatch := s.dispatchWithTimeout(notifier.NotificationContext{
			EventID:        inserted,
			MonitorID:      monitor.ID,
			MonitorName:    monitor.Name,
			Host:           monitor.Host,
			Port:           monitor.Port,
			Status:         evaluation.Status,
			Severity:       evaluation.Severity,
			ExpiresAt:      expiresAt,
			DaysRemaining:  evaluation.DaysRemaining,
			Fingerprint256: fingerprint,
		}, title, message)

		notification = &NotificationSummary{Sent: dispatch.Sent, Failed: dispatch.Failed}
	}

	logCheckOutcome(monitor, evaluation)

	return CheckOutcome{
		MonitorID:      monitor.ID,
		Status:         evaluation.Status,
		Severity:       evaluation.Severity,
		DaysRemaining:  evaluation.DaysRemaining,
		Tier:           evaluation.Tier,
		Issues:         evaluation.Issues,
		Error:          lastError,
		Fingerprint256: fingerprint,
		ExpiresAt:      expiresAt,
		EventID:        eventID,
		Notification:   notification,
	}, nil
}

// logCheckOutcome 把单次检测结论写进运行日志，便于事后排查与审计。
func logCheckOutcome(monitor domain.Monitor, evaluation domain.Evaluation) {
	days := "未知"
	if evaluation.DaysRemaining != nil {
		days = formatNumber(*evaluation.DaysRemaining) + " 天"
	}
	logging.Infof("[check] %s（%s:%d）检测完成：%s，剩余 %s",
		monitor.Name, monitor.Host, monitor.Port, evaluation.Status, days)
}

// dispatchWithTimeout 带超时的等待，避免渠道卡死拖住检测流程。
func (s *Service) dispatchWithTimeout(context notifier.NotificationContext, title string, message string) notifier.DispatchResult {
	result := make(chan notifier.DispatchResult, 1)
	go func() {
		result <- notifier.DispatchEvent(s.db, context, title, message, s.cfg.BaseURL)
	}()

	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()

	select {
	case value := <-result:
		return value
	case <-timer.C:
		return notifier.DispatchResult{}
	}
}

// insertCertificate 把一次采集结果写入证书历史表。
func (s *Service) insertCertificate(monitorID int64, snapshot *domain.CertificateSnapshot, evaluation domain.Evaluation) error {
	var san *string
	if len(snapshot.SubjectAltName) > 0 {
		encoded, err := json.Marshal(snapshot.SubjectAltName)
		if err != nil {
			return err
		}
		value := string(encoded)
		san = &value
	}

	chainPayload := chainRecord{
		Subjects:   snapshot.Chain.Subjects,
		Issuers:    snapshot.Chain.Issuers,
		SelfSigned: snapshot.Chain.SelfSigned,
		Trusted:    snapshot.Chain.Trusted,
		Errors:     snapshot.Chain.Errors,
	}
	chainBytes, err := json.Marshal(chainPayload)
	if err != nil {
		return err
	}
	chainValue := string(chainBytes)

	chainLength := snapshot.Chain.Length
	selfSigned := boolToInt(snapshot.Chain.SelfSigned)
	chainTrusted := boolToInt(snapshot.Chain.Trusted)
	hostnameMatches := boolToInt(snapshot.Chain.HostnameMatches)

	status := evaluation.Status
	severity := evaluation.Severity

	_, err = store.InsertCertificate(s.db, store.CertificateInput{
		MonitorID:          monitorID,
		Fingerprint256:     snapshot.Fingerprint256,
		Subject:            &snapshot.Subject,
		Issuer:             &snapshot.Issuer,
		SerialNumber:       &snapshot.SerialNumber,
		SAN:                san,
		ValidFrom:          &snapshot.ValidFrom,
		ValidTo:            &snapshot.ValidTo,
		DaysRemaining:      evaluation.DaysRemaining,
		KeyAlgorithm:       &snapshot.KeyAlgorithm,
		KeySize:            snapshot.KeySize,
		SignatureAlgorithm: snapshot.SignatureAlgorithm,
		Protocol:           snapshot.Protocol,
		ChainLength:        &chainLength,
		Chain:              &chainValue,
		SelfSigned:         &selfSigned,
		ChainTrusted:       &chainTrusted,
		HostnameMatches:    &hostnameMatches,
		Status:             &status,
		Severity:           &severity,
		Error:              nil,
	})
	return err
}

// chainRecord 证书链在库里的存储格式。
type chainRecord struct {
	Subjects   []string `json:"subjects"`
	Issuers    []string `json:"issuers"`
	SelfSigned bool     `json:"selfSigned"`
	Trusted    bool     `json:"trusted"`
	Errors     []string `json:"errors"`
}

func minInt(a int, b int) int {
	if a < b {
		return a
	}
	return b
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func stringOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func joinWith(items []string, separator string) string {
	result := ""
	for index, item := range items {
		if index > 0 {
			result += separator
		}
		result += item
	}
	return result
}

// itoa 整数转字符串。
func itoa(value int) string {
	return strconv.Itoa(value)
}

// formatNumber 数字转字符串，整数不带小数点。
func formatNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
