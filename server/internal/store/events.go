package store

import (
	"database/sql"

	"github.com/WMD001/cert-monitor/server/internal/domain"
)

// eventColumns 事件表的字段顺序。
const eventColumns = `id, monitor_id, type, from_status, to_status, severity, title, message,
	fingerprint256, expires_at, days_remaining, acknowledged_at, notified_at, created_at`

// EventInput 一条告警事件。
type EventInput struct {
	MonitorID      int64
	Type           domain.EventType
	FromStatus     *domain.MonitorStatus
	ToStatus       *domain.MonitorStatus
	Severity       domain.Severity
	Title          string
	Message        *string
	Fingerprint256 *string
	ExpiresAt      *string
	DaysRemaining  *float64
}

// EventQuery 事件列表的过滤条件。
type EventQuery struct {
	// MonitorID 按监控项过滤，0 表示不过滤
	MonitorID int64
	// HasAcknowledged 表示是否按确认状态过滤
	HasAcknowledged bool
	// Acknowledged 目标确认状态
	Acknowledged bool
	// Limit 返回条数上限
	Limit int
}

// scanEvent 从一行结果里读出事件。
func scanEvent(rows *sql.Rows) (domain.Event, error) {
	var (
		event                      domain.Event
		fromStatus, toStatus       sql.NullString
		message, fingerprint       sql.NullString
		expiresAt                  sql.NullString
		acknowledgedAt, notifiedAt sql.NullString
		daysRemaining              sql.NullFloat64
	)

	if err := rows.Scan(
		&event.ID,
		&event.MonitorID,
		&event.Type,
		&fromStatus,
		&toStatus,
		&event.Severity,
		&event.Title,
		&message,
		&fingerprint,
		&expiresAt,
		&daysRemaining,
		&acknowledgedAt,
		&notifiedAt,
		&event.CreatedAt,
	); err != nil {
		return domain.Event{}, err
	}

	event.FromStatus = nullStatus(fromStatus)
	event.ToStatus = nullStatus(toStatus)
	event.Message = nullString(message)
	event.Fingerprint256 = nullString(fingerprint)
	event.ExpiresAt = nullString(expiresAt)
	event.DaysRemaining = nullFloat(daysRemaining)
	event.AcknowledgedAt = nullString(acknowledgedAt)
	event.NotifiedAt = nullString(notifiedAt)

	return event, nil
}

// InsertEvent 写入一条事件，返回自增 ID。
func InsertEvent(ex Execer, input EventInput) (int64, error) {
	return Insert(ex, `INSERT INTO events (
       monitor_id, type, from_status, to_status, severity, title, message,
       fingerprint256, expires_at, days_remaining, created_at
     ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		input.MonitorID,
		string(input.Type),
		statusArg(input.FromStatus),
		statusArg(input.ToStatus),
		string(input.Severity),
		input.Title,
		input.Message,
		input.Fingerprint256,
		input.ExpiresAt,
		input.DaysRemaining,
		NowISO(),
	)
}

// ListEvents 列出事件，附带所属监控项的名称与地址。
func ListEvents(ex Execer, query EventQuery) ([]domain.Event, error) {
	conditions := []string{}
	values := []any{}

	if query.MonitorID > 0 {
		conditions = append(conditions, "e.monitor_id = ?")
		values = append(values, query.MonitorID)
	}
	if query.HasAcknowledged {
		if query.Acknowledged {
			conditions = append(conditions, "e.acknowledged_at IS NOT NULL")
		} else {
			conditions = append(conditions, "e.acknowledged_at IS NULL")
		}
	}

	where := ""
	if len(conditions) > 0 {
		where = "WHERE " + joinConditions(conditions)
	}
	values = append(values, query.Limit)

	rows, err := ex.Query(`SELECT e.id, e.monitor_id, e.type, e.from_status, e.to_status, e.severity,
       e.title, e.message, e.fingerprint256, e.expires_at, e.days_remaining,
       e.acknowledged_at, e.notified_at, e.created_at,
       m.name AS monitor_name, m.host AS monitor_host, m.port AS monitor_port
      FROM events e
      LEFT JOIN monitors m ON m.id = e.monitor_id
      `+where+`
      ORDER BY e.created_at DESC, e.id DESC
      LIMIT ?`, values...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := []domain.Event{}
	for rows.Next() {
		var (
			event                      domain.Event
			fromStatus, toStatus       sql.NullString
			message, fingerprint       sql.NullString
			expiresAt                  sql.NullString
			acknowledgedAt, notifiedAt sql.NullString
			daysRemaining              sql.NullFloat64
			monitorName, monitorHost   sql.NullString
			monitorPort                sql.NullInt64
		)

		if err := rows.Scan(
			&event.ID,
			&event.MonitorID,
			&event.Type,
			&fromStatus,
			&toStatus,
			&event.Severity,
			&event.Title,
			&message,
			&fingerprint,
			&expiresAt,
			&daysRemaining,
			&acknowledgedAt,
			&notifiedAt,
			&event.CreatedAt,
			&monitorName,
			&monitorHost,
			&monitorPort,
		); err != nil {
			return nil, err
		}

		event.FromStatus = nullStatus(fromStatus)
		event.ToStatus = nullStatus(toStatus)
		event.Message = nullString(message)
		event.Fingerprint256 = nullString(fingerprint)
		event.ExpiresAt = nullString(expiresAt)
		event.DaysRemaining = nullFloat(daysRemaining)
		event.AcknowledgedAt = nullString(acknowledgedAt)
		event.NotifiedAt = nullString(notifiedAt)
		event.MonitorName = nullString(monitorName)
		event.MonitorHost = nullString(monitorHost)
		event.MonitorPort = nullInt(monitorPort)

		events = append(events, event)
	}
	return events, rows.Err()
}

// GetEvent 按 ID 取事件，不存在时返回 nil。
func GetEvent(ex Execer, id int64) (*domain.Event, error) {
	rows, err := ex.Query("SELECT "+eventColumns+" FROM events WHERE id = ?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, rows.Err()
	}
	event, err := scanEvent(rows)
	if err != nil {
		return nil, err
	}
	return &event, nil
}

// AcknowledgeEvent 确认一条事件，返回是否真的确认了。
func AcknowledgeEvent(ex Execer, id int64) (bool, error) {
	event, err := GetEvent(ex, id)
	if err != nil {
		return false, err
	}
	if event == nil {
		return false, nil
	}
	if _, err := ex.Exec("UPDATE events SET acknowledged_at = ? WHERE id = ?", NowISO(), id); err != nil {
		return false, err
	}
	return true, nil
}

// MarkEventNotified 标记事件已被通知。
func MarkEventNotified(ex Execer, id int64) error {
	_, err := ex.Exec("UPDATE events SET notified_at = ? WHERE id = ?", NowISO(), id)
	return err
}
