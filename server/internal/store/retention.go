package store

import (
	"strconv"
	"strings"
	"time"
)

// 历史数据保留策略。
//
// certificates / events / notification_logs 三张表只增不减，
// 长期运行会把 SQLite 文件撑大、拖慢查询，这里按天清理过期行。

// RetentionOptions 保留策略的天数配置。
type RetentionOptions struct {
	// CertificatesDays 证书采集记录保留天数（按 fetched_at 判断），<= 0 表示不清理
	CertificatesDays int
	// EventsDays 事件记录保留天数（按 created_at 判断），<= 0 表示不清理
	EventsDays int
	// NotificationLogsDays 推送日志保留天数（按 created_at 判断），<= 0 表示不清理
	NotificationLogsDays int
	// CleanupIntervalMs 清理间隔（毫秒），仅用于描述，可选
	CleanupIntervalMs int
}

// CleanupResult 每张表实际删除的行数。
type CleanupResult struct {
	Certificates     int
	Events           int
	NotificationLogs int
}

// dayMillis 一天的毫秒数。
const dayMillis = 24 * 60 * 60 * 1000

// RetentionCutoff 计算过期截止时间：早于该时间戳的行视为过期。
//
// 统一用 ISO 串比较，与库内写入的时间格式一致。
func RetentionCutoff(days int, now time.Time) string {
	return now.UTC().Add(-time.Duration(days) * dayMillis * time.Millisecond).Format(ISOLayout)
}

// deleteExpiredRows 删除指定表中早于截止时间的行，返回删除行数。
//
// 先数后删并包在事务里，避免统计值与实际删除量对不上。
func deleteExpiredRows(db *DB, selectSQL string, deleteSQL string, days int, now time.Time) (int, error) {
	cutoff := RetentionCutoff(days, now)
	count := 0

	err := db.InTransaction(func(tx Execer) error {
		if err := tx.QueryRow(selectSQL, cutoff).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return nil
		}
		_, err := tx.Exec(deleteSQL, cutoff)
		return err
	})
	return count, err
}

// CleanupOldData 按保留策略清理过期数据。
//
// 天数为 0 或负数时跳过对应表（保留全部历史）。
// 删除顺序：证书记录 -> 推送日志 -> 事件，
// 先删子表再删父表，避免事件被删除时级联带走的推送日志影响统计。
func CleanupOldData(db *DB, options RetentionOptions) (CleanupResult, error) {
	result := CleanupResult{}
	now := time.Now()

	if options.CertificatesDays > 0 {
		count, err := deleteExpiredRows(db,
			"SELECT COUNT(*) AS count FROM certificates WHERE fetched_at < ?",
			"DELETE FROM certificates WHERE fetched_at < ?",
			options.CertificatesDays, now)
		if err != nil {
			return result, err
		}
		result.Certificates = count
	}

	if options.NotificationLogsDays > 0 {
		count, err := deleteExpiredRows(db,
			"SELECT COUNT(*) AS count FROM notification_logs WHERE created_at < ?",
			"DELETE FROM notification_logs WHERE created_at < ?",
			options.NotificationLogsDays, now)
		if err != nil {
			return result, err
		}
		result.NotificationLogs = count
	}

	if options.EventsDays > 0 {
		count, err := deleteExpiredRows(db,
			"SELECT COUNT(*) AS count FROM events WHERE created_at < ?",
			"DELETE FROM events WHERE created_at < ?",
			options.EventsDays, now)
		if err != nil {
			return result, err
		}
		result.Events = count
	}

	return result, nil
}

// describeDays 把天数描述成中文。
func describeDays(days int) string {
	if days > 0 {
		return "保留最近 " + strconv.Itoa(days) + " 天"
	}
	return "不清理（永久保留）"
}

// DescribeRetention 生成保留策略的中文描述，用于启动日志与部署文档。
func DescribeRetention(options RetentionOptions) string {
	lines := []string{
		"证书采集记录：" + describeDays(options.CertificatesDays),
		"事件记录：" + describeDays(options.EventsDays),
		"推送日志：" + describeDays(options.NotificationLogsDays),
	}
	if options.CleanupIntervalMs > 0 {
		hours := float64(options.CleanupIntervalMs) / 3_600_000
		lines = append(lines, "清理间隔：每 "+strconv.FormatFloat(hours, 'f', -1, 64)+" 小时执行一次")
	}
	return strings.Join(lines, "\n")
}
