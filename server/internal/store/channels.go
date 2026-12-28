package store

import (
	"database/sql"
	"strings"

	"github.com/WMD001/cert-monitor/server/internal/domain"
)

// channelColumns 通知渠道的字段顺序。
const channelColumns = `id, name, type, config, enabled, min_severity, created_at, updated_at`

// ChannelInput 通知渠道的写入字段。
type ChannelInput struct {
	Name        string
	Type        domain.ChannelType
	Config      string
	Enabled     int
	MinSeverity domain.Severity
}

// ChannelPatch 通知渠道的局部更新字段，nil 表示本次不修改。
type ChannelPatch struct {
	Name        *string
	Type        *domain.ChannelType
	Config      *string
	Enabled     *int
	MinSeverity *domain.Severity
}

// scanChannel 从一行结果里读出通知渠道。
func scanChannel(rows *sql.Rows) (domain.Channel, error) {
	var channel domain.Channel
	if err := rows.Scan(
		&channel.ID,
		&channel.Name,
		&channel.Type,
		&channel.Config,
		&channel.Enabled,
		&channel.MinSeverity,
		&channel.CreatedAt,
		&channel.UpdatedAt,
	); err != nil {
		return domain.Channel{}, err
	}
	return channel, nil
}

// ListChannels 按创建时间倒序列出全部通知渠道。
func ListChannels(ex Execer) ([]domain.Channel, error) {
	rows, err := ex.Query("SELECT " + channelColumns + " FROM channels ORDER BY created_at DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	channels := []domain.Channel{}
	for rows.Next() {
		channel, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		channels = append(channels, channel)
	}
	return channels, rows.Err()
}

// GetChannel 按 ID 取通知渠道，不存在时返回 nil。
func GetChannel(ex Execer, id int64) (*domain.Channel, error) {
	rows, err := ex.Query("SELECT "+channelColumns+" FROM channels WHERE id = ?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, rows.Err()
	}
	channel, err := scanChannel(rows)
	if err != nil {
		return nil, err
	}
	return &channel, nil
}

// InsertChannel 新建通知渠道，返回自增 ID。
func InsertChannel(ex Execer, input ChannelInput) (int64, error) {
	timestamp := NowISO()
	return Insert(ex, `INSERT INTO channels (name, type, config, enabled, min_severity, created_at, updated_at)
     VALUES (?, ?, ?, ?, ?, ?, ?)`,
		input.Name,
		string(input.Type),
		input.Config,
		input.Enabled,
		string(input.MinSeverity),
		timestamp,
		timestamp,
	)
}

// UpdateChannel 局部更新通知渠道。
func UpdateChannel(ex Execer, id int64, patch ChannelPatch) error {
	fields := []string{}
	values := []any{}

	if patch.Name != nil {
		fields = append(fields, "name = ?")
		values = append(values, *patch.Name)
	}
	if patch.Type != nil {
		fields = append(fields, "type = ?")
		values = append(values, string(*patch.Type))
	}
	if patch.Config != nil {
		fields = append(fields, "config = ?")
		values = append(values, *patch.Config)
	}
	if patch.Enabled != nil {
		fields = append(fields, "enabled = ?")
		values = append(values, *patch.Enabled)
	}
	if patch.MinSeverity != nil {
		fields = append(fields, "min_severity = ?")
		values = append(values, string(*patch.MinSeverity))
	}

	if len(fields) == 0 {
		return nil
	}

	fields = append(fields, "updated_at = ?")
	values = append(values, NowISO(), id)

	// SET 子句用逗号连接，不能用 joinConditions（那是给 WHERE 用的 " AND " 连接，
	// 拼在这里会被 SQLite 当成一个布尔表达式，整条赋值退化成 name = 0）。
	_, err := ex.Exec("UPDATE channels SET "+strings.Join(fields, ", ")+" WHERE id = ?", values...)
	return err
}

// DeleteChannel 删除通知渠道，返回是否真的删掉了。
func DeleteChannel(ex Execer, id int64) (bool, error) {
	channel, err := GetChannel(ex, id)
	if err != nil {
		return false, err
	}
	if channel == nil {
		return false, nil
	}
	if _, err := ex.Exec("DELETE FROM channels WHERE id = ?", id); err != nil {
		return false, err
	}
	return true, nil
}
