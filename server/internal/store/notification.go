package store

// 推送日志：记录每一次通知投递的结果。

// NotificationStatus 推送结果。
const (
	NotificationSent   = "sent"
	NotificationFailed = "failed"
)

// NotificationLogCount 按推送结果与渠道类型统计的通知记录数。
type NotificationLogCount struct {
	Status      string `json:"status"`
	ChannelType string `json:"channel_type"`
	Count       int    `json:"count"`
}

// InsertNotificationLog 写入一条推送日志。
func InsertNotificationLog(ex Execer, channelID int64, eventID *int64, status string, failure *string) error {
	_, err := ex.Exec(
		"INSERT INTO notification_logs (channel_id, event_id, status, error, created_at) VALUES (?, ?, ?, ?, ?)",
		channelID, eventID, status, failure, NowISO(),
	)
	return err
}

// CountNotificationLogsByStatus 按推送结果与渠道类型统计通知记录数。
//
// 渠道已删除的记录归为 unknown。
func CountNotificationLogsByStatus(ex Execer) ([]NotificationLogCount, error) {
	rows, err := ex.Query(`SELECT n.status AS status,
            COALESCE(c.type, 'unknown') AS channel_type,
            COUNT(*) AS count
       FROM notification_logs n
       LEFT JOIN channels c ON c.id = n.channel_id
      GROUP BY n.status, c.type`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := []NotificationLogCount{}
	for rows.Next() {
		var item NotificationLogCount
		if err := rows.Scan(&item.Status, &item.ChannelType, &item.Count); err != nil {
			return nil, err
		}
		counts = append(counts, item)
	}
	return counts, rows.Err()
}
