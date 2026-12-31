package store

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/WMD001/cert-monitor/server/internal/domain"
)

// monitorColumns 监控项的字段顺序，查询与扫描共用，避免两处不同步。
const monitorColumns = `id, name, host, port, sni, resolve_ip, check_type, frequency_minutes,
	threshold_days, enabled, current_status, current_severity, current_tier, current_expires_at,
	days_remaining, fingerprint256, last_checked_at, next_check_at, last_error, created_at, updated_at,
	manual_expires_at`

// MonitorInput 新建监控项时的字段。
type MonitorInput struct {
	Name             string
	Host             string
	Port             int
	SNI              *string
	ResolveIP        *string
	CheckType        string
	FrequencyMinutes int
	ThresholdDays    *int
	Enabled          int
	NextCheckAt      *string
	ManualExpiresAt  *string
}

// MonitorPatch 更新监控项时的字段。
//
// 指针为 nil 表示「本次不修改」，Optional* 则能区分「没传」与「显式置空」。
type MonitorPatch struct {
	Name             *string
	Host             *string
	CheckType        *string
	Port             *int
	SNI              OptionalString
	ResolveIP        OptionalString
	FrequencyMinutes *int
	ThresholdDays    OptionalInt
	Enabled          *int
	NextCheckAt      OptionalString
	LastCheckedAt    OptionalString
	CurrentTier      OptionalInt
	ManualExpiresAt  OptionalString
}

// CheckResultFields 一次检测的结论，用于回写监控项状态。
type CheckResultFields struct {
	CurrentStatus    domain.MonitorStatus
	CurrentSeverity  domain.Severity
	CurrentTier      *int
	CurrentExpiresAt *string
	DaysRemaining    *float64
	Fingerprint256   *string
	LastCheckedAt    string
	NextCheckAt      string
	LastError        *string
}

// scanMonitor 从一行结果里读出监控项。
func scanMonitor(rows *sql.Rows) (domain.Monitor, error) {
	var (
		monitor                                 domain.Monitor
		sni, resolveIP, currentExpiresAt        sql.NullString
		fingerprint, lastCheckedAt, nextCheckAt sql.NullString
		lastError                               sql.NullString
		currentStatus, currentSeverity          sql.NullString
		manualExpiresAt                         sql.NullString
		thresholdDays, currentTier              sql.NullInt64
		daysRemaining                           sql.NullFloat64
	)

	if err := rows.Scan(
		&monitor.ID,
		&monitor.Name,
		&monitor.Host,
		&monitor.Port,
		&sni,
		&resolveIP,
		&monitor.CheckType,
		&monitor.FrequencyMinutes,
		&thresholdDays,
		&monitor.Enabled,
		&currentStatus,
		&currentSeverity,
		&currentTier,
		&currentExpiresAt,
		&daysRemaining,
		&fingerprint,
		&lastCheckedAt,
		&nextCheckAt,
		&lastError,
		&monitor.CreatedAt,
		&monitor.UpdatedAt,
		&manualExpiresAt,
	); err != nil {
		return domain.Monitor{}, err
	}

	monitor.SNI = nullString(sni)
	monitor.ResolveIP = nullString(resolveIP)
	monitor.CurrentStatus = nullStatus(currentStatus)
	monitor.CurrentSeverity = nullSeverity(currentSeverity)
	monitor.CurrentTier = nullInt(currentTier)
	monitor.CurrentExpiresAt = nullString(currentExpiresAt)
	monitor.DaysRemaining = nullFloat(daysRemaining)
	monitor.Fingerprint256 = nullString(fingerprint)
	monitor.LastCheckedAt = nullString(lastCheckedAt)
	monitor.NextCheckAt = nullString(nextCheckAt)
	monitor.LastError = nullString(lastError)
	monitor.ThresholdDays = nullInt(thresholdDays)
	monitor.ManualExpiresAt = nullString(manualExpiresAt)

	return monitor, nil
}

// ListMonitors 按创建时间倒序列出全部监控项。
func ListMonitors(ex Execer) ([]domain.Monitor, error) {
	rows, err := ex.Query("SELECT " + monitorColumns + " FROM monitors ORDER BY created_at DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	monitors := []domain.Monitor{}
	for rows.Next() {
		monitor, err := scanMonitor(rows)
		if err != nil {
			return nil, err
		}
		monitors = append(monitors, monitor)
	}
	return monitors, rows.Err()
}

// GetMonitor 按 ID 取监控项，不存在时返回 nil。
func GetMonitor(ex Execer, id int64) (*domain.Monitor, error) {
	rows, err := ex.Query("SELECT "+monitorColumns+" FROM monitors WHERE id = ?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, rows.Err()
	}
	monitor, err := scanMonitor(rows)
	if err != nil {
		return nil, err
	}
	return &monitor, nil
}

// InsertMonitor 新建监控项，返回自增 ID。
func InsertMonitor(ex Execer, input MonitorInput) (int64, error) {
	timestamp := NowISO()
	return Insert(ex, `INSERT INTO monitors (
       name, host, port, sni, resolve_ip, check_type, frequency_minutes,
       threshold_days, enabled, next_check_at, created_at, updated_at, manual_expires_at
     ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		input.Name,
		input.Host,
		input.Port,
		input.SNI,
		input.ResolveIP,
		input.CheckType,
		input.FrequencyMinutes,
		input.ThresholdDays,
		input.Enabled,
		input.NextCheckAt,
		timestamp,
		timestamp,
		input.ManualExpiresAt,
	)
}

// UpdateMonitor 局部更新监控项。
//
// 只更新请求里真正出现的字段，没有字段时直接返回，不写 updated_at。
func UpdateMonitor(ex Execer, id int64, patch MonitorPatch) error {
	fields := []string{}
	values := []any{}

	assignString := func(column string, value *string) {
		fields = append(fields, column+" = ?")
		values = append(values, value)
	}
	assignInt := func(column string, value *int) {
		fields = append(fields, column+" = ?")
		values = append(values, value)
	}
	assignOptionalString := func(column string, value OptionalString) {
		if !value.Set {
			return
		}
		fields = append(fields, column+" = ?")
		values = append(values, value.Value)
	}
	assignOptionalInt := func(column string, value OptionalInt) {
		if !value.Set {
			return
		}
		fields = append(fields, column+" = ?")
		values = append(values, value.Value)
	}

	if patch.Name != nil {
		assignString("name", patch.Name)
	}
	if patch.Host != nil {
		assignString("host", patch.Host)
	}
	if patch.CheckType != nil {
		assignString("check_type", patch.CheckType)
	}
	if patch.Port != nil {
		assignInt("port", patch.Port)
	}
	assignOptionalString("sni", patch.SNI)
	assignOptionalString("resolve_ip", patch.ResolveIP)
	if patch.FrequencyMinutes != nil {
		assignInt("frequency_minutes", patch.FrequencyMinutes)
	}
	assignOptionalInt("threshold_days", patch.ThresholdDays)
	if patch.Enabled != nil {
		assignInt("enabled", patch.Enabled)
	}
	assignOptionalString("next_check_at", patch.NextCheckAt)
	assignOptionalString("last_checked_at", patch.LastCheckedAt)
	assignOptionalInt("current_tier", patch.CurrentTier)
	assignOptionalString("manual_expires_at", patch.ManualExpiresAt)

	if len(fields) == 0 {
		return nil
	}

	fields = append(fields, "updated_at = ?")
	values = append(values, NowISO(), id)

	_, err := ex.Exec("UPDATE monitors SET "+strings.Join(fields, ", ")+" WHERE id = ?", values...)
	return err
}

// DeleteMonitor 删除监控项，返回是否真的删掉了。
func DeleteMonitor(ex Execer, id int64) (bool, error) {
	monitor, err := GetMonitor(ex, id)
	if err != nil {
		return false, err
	}
	if monitor == nil {
		return false, nil
	}
	if _, err := ex.Exec("DELETE FROM monitors WHERE id = ?", id); err != nil {
		return false, err
	}
	return true, nil
}

// idPlaceholders 为 IN 查询生成与 ids 等长的占位符串。
func idPlaceholders(count int) string {
	if count <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", count), ",")
}

// DeleteMonitors 批量删除监控项，返回实际删除的条数。
// certificates / events 通过外键 ON DELETE CASCADE 一并清理。
func DeleteMonitors(ex Execer, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	result, err := ex.Exec("DELETE FROM monitors WHERE id IN ("+idPlaceholders(len(ids))+")", args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// SetMonitorsEnabled 批量启用或暂停监控项，返回实际更新的条数。
// 从暂停切换为启用时把 next_check_at 置为 now，让目标立即进入调度队列。
func SetMonitorsEnabled(ex Execer, ids []int64, enabled int, now string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	args := []any{enabled, enabled, now, now}
	for _, id := range ids {
		args = append(args, id)
	}
	query := `UPDATE monitors SET
       enabled = ?,
       next_check_at = CASE WHEN enabled = 0 AND ? = 1 THEN ? ELSE next_check_at END,
       updated_at = ?
     WHERE id IN (` + idPlaceholders(len(ids)) + `)`
	result, err := ex.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// FindDueMonitors 查询到期需要检测的监控项。
func FindDueMonitors(ex Execer, limit int) ([]domain.Monitor, error) {
	rows, err := ex.Query(`SELECT `+monitorColumns+` FROM monitors
      WHERE enabled = 1
        AND (next_check_at IS NULL OR next_check_at <= ?)
      ORDER BY COALESCE(next_check_at, created_at) ASC
      LIMIT ?`, NowISO(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	monitors := []domain.Monitor{}
	for rows.Next() {
		monitor, err := scanMonitor(rows)
		if err != nil {
			return nil, err
		}
		monitors = append(monitors, monitor)
	}
	return monitors, rows.Err()
}

// SaveCheckResult 回写一次检测的结论。
func SaveCheckResult(ex Execer, id int64, fields CheckResultFields) error {
	_, err := ex.Exec(`UPDATE monitors SET
       current_status = ?, current_severity = ?, current_tier = ?, current_expires_at = ?,
       days_remaining = ?, fingerprint256 = ?, last_checked_at = ?,
       next_check_at = ?, last_error = ?, updated_at = ?
     WHERE id = ?`,
		string(fields.CurrentStatus),
		string(fields.CurrentSeverity),
		fields.CurrentTier,
		fields.CurrentExpiresAt,
		fields.DaysRemaining,
		fields.Fingerprint256,
		fields.LastCheckedAt,
		fields.NextCheckAt,
		fields.LastError,
		NowISO(),
		id,
	)
	return err
}

// CountMonitorsByStatus 按当前状态统计监控项数量。
func CountMonitorsByStatus(ex Execer) (map[string]int, error) {
	rows, err := ex.Query("SELECT current_status, COUNT(*) AS count FROM monitors GROUP BY current_status")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := map[string]int{}
	for rows.Next() {
		var (
			status sql.NullString
			count  int
		)
		if err := rows.Scan(&status, &count); err != nil {
			return nil, err
		}
		key := "unchecked"
		if status.Valid {
			key = status.String
		}
		result[key] = count
	}
	return result, rows.Err()
}

// CountEventsByType 按类型统计事件数量。
func CountEventsByType(ex Execer) (map[string]int, error) {
	rows, err := ex.Query("SELECT type, COUNT(*) AS count FROM events GROUP BY type")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := map[string]int{}
	for rows.Next() {
		var (
			eventType string
			count     int
		)
		if err := rows.Scan(&eventType, &count); err != nil {
			return nil, err
		}
		result[eventType] = count
	}
	return result, rows.Err()
}

// CountUnacknowledgedEvents 统计尚未确认的事件数量。
func CountUnacknowledgedEvents(ex Execer) (int, error) {
	var count int
	err := ex.QueryRow("SELECT COUNT(*) AS count FROM events WHERE acknowledged_at IS NULL").Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("统计未确认事件失败：%w", err)
	}
	return count, nil
}
