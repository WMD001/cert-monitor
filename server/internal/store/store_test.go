package store_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

// 本文件覆盖存储层：迁移、监控项、证书记录、事件、通知渠道、
// 保留策略与 Prometheus 指标渲染。

// newTestDB 开一个内存库并建好全部表，测试结束后自动关闭。
//
// :memory: 库每个连接独立，store 包内部已经用 SetMaxOpenConns(1) 固定成单连接，
// 所以包外测试只要一直用同一个句柄即可。
func newTestDB(t *testing.T) *store.DB {
	t.Helper()

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("打开内存库失败：%v", err)
	}
	if err := store.Migrate(db); err != nil {
		_ = db.Close()
		t.Fatalf("执行迁移失败：%v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})
	return db
}

// TestMigrateCreatesAllTables 迁移后应建出全部业务表。
func TestMigrateCreatesAllTables(t *testing.T) {
	db := newTestDB(t)

	tables := []string{
		"monitors",
		"certificates",
		"events",
		"channels",
		"notification_logs",
		"schema_migrations",
	}
	for _, table := range tables {
		var name string
		err := db.QueryRow(
			"SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", table,
		).Scan(&name)
		if err != nil {
			t.Errorf("表 %s 不存在：%v", table, err)
			continue
		}
		if name != table {
			t.Errorf("表名 = %q, want %q", name, table)
		}
	}
}

// TestMigrateIsIdempotent 重复执行迁移应当无副作用。
//
// 迁移脚本末尾有两条 ALTER TABLE，重复执行必然报「列已存在」，
// 所以这里能跑通就说明版本号被正确记录并跳过了。
func TestMigrateIsIdempotent(t *testing.T) {
	db := newTestDB(t)

	for round := 1; round <= 2; round++ {
		if err := store.Migrate(db); err != nil {
			t.Fatalf("第 %d 次重复迁移失败：%v", round, err)
		}
	}

	var count int
	if err := db.QueryRow("SELECT COUNT(*) AS count FROM schema_migrations").Scan(&count); err != nil {
		t.Fatalf("统计已应用迁移失败：%v", err)
	}
	if count != len(store.Migrations) {
		t.Errorf("已应用的迁移版本数 = %d, want %d", count, len(store.Migrations))
	}

	// 迁移脚本末尾追加的两列必须真实存在
	columns := []struct {
		query string
		name  string
	}{
		{query: "SELECT COUNT(*) AS count FROM pragma_table_info('monitors') WHERE name = 'current_tier'", name: "monitors.current_tier"},
		{query: "SELECT COUNT(*) AS count FROM pragma_table_info('certificates') WHERE name = 'chain'", name: "certificates.chain"},
	}
	for _, column := range columns {
		var found int
		if err := db.QueryRow(column.query).Scan(&found); err != nil {
			t.Fatalf("查询列 %s 失败：%v", column.name, err)
		}
		if found != 1 {
			t.Errorf("列 %s 不存在", column.name)
		}
	}
}

// TestMonitorLifecycle 监控项的写入、读取、更新与删除。
func TestMonitorLifecycle(t *testing.T) {
	db := newTestDB(t)

	sni := "sni.example.com"
	resolveIP := "203.0.113.10"
	thresholdDays := 30

	id, err := store.InsertMonitor(db, store.MonitorInput{
		Name:             "示例目标",
		Host:             "example.com",
		Port:             443,
		SNI:              &sni,
		ResolveIP:        &resolveIP,
		CheckType:        "tls",
		FrequencyMinutes: 1440,
		ThresholdDays:    &thresholdDays,
		Enabled:          1,
	})
	if err != nil {
		t.Fatalf("写入监控项失败：%v", err)
	}

	monitor, err := store.GetMonitor(db, id)
	if err != nil {
		t.Fatalf("读取监控项失败：%v", err)
	}
	if monitor == nil {
		t.Fatalf("监控项 %d 不存在", id)
	}
	if monitor.Name != "示例目标" || monitor.Host != "example.com" || monitor.Port != 443 {
		t.Errorf("监控项 = %+v, 字段与写入值不一致", monitor)
	}
	if monitor.SNI == nil || *monitor.SNI != sni {
		t.Errorf("sni = %v, want %q", monitor.SNI, sni)
	}
	if monitor.ThresholdDays == nil || *monitor.ThresholdDays != thresholdDays {
		t.Errorf("threshold_days = %v, want %d", monitor.ThresholdDays, thresholdDays)
	}
	if monitor.Enabled != 1 {
		t.Errorf("enabled = %d, want 1", monitor.Enabled)
	}

	// 列表里应能查到刚才写入的监控项
	monitors, err := store.ListMonitors(db)
	if err != nil {
		t.Fatalf("列出监控项失败：%v", err)
	}
	if len(monitors) != 1 {
		t.Fatalf("监控项数量 = %d, want 1", len(monitors))
	}
	if monitors[0].ID != id {
		t.Errorf("列表首项 ID = %d, want %d", monitors[0].ID, id)
	}

	// 只改名字，其余字段保持不变
	newName := "改名后的目标"
	if err := store.UpdateMonitor(db, id, store.MonitorPatch{Name: &newName}); err != nil {
		t.Fatalf("更新监控项失败：%v", err)
	}
	monitor, err = store.GetMonitor(db, id)
	if err != nil {
		t.Fatalf("重新读取监控项失败：%v", err)
	}
	if monitor.Name != newName {
		t.Errorf("name = %q, want %q", monitor.Name, newName)
	}
	if monitor.Host != "example.com" || monitor.Port != 443 || monitor.Enabled != 1 {
		t.Errorf("只改名字时其它字段被改动：%+v", monitor)
	}
	if monitor.SNI == nil || *monitor.SNI != sni {
		t.Errorf("只改名字时 sni 被改动：%v", monitor.SNI)
	}
	if monitor.ThresholdDays == nil || *monitor.ThresholdDays != thresholdDays {
		t.Errorf("只改名字时 threshold_days 被改动：%v", monitor.ThresholdDays)
	}

	// 显式置空：Optional 字段要能区分「没传」与「传 null」
	if err := store.UpdateMonitor(db, id, store.MonitorPatch{
		SNI: store.OptionalString{Set: true, Value: nil},
	}); err != nil {
		t.Fatalf("置空 sni 失败：%v", err)
	}
	monitor, err = store.GetMonitor(db, id)
	if err != nil {
		t.Fatalf("重新读取监控项失败：%v", err)
	}
	if monitor.SNI != nil {
		t.Errorf("sni = %v, want nil", *monitor.SNI)
	}
	// 没传的字段不能被清掉
	if monitor.ResolveIP == nil || *monitor.ResolveIP != resolveIP {
		t.Errorf("resolve_ip = %v, want %q", monitor.ResolveIP, resolveIP)
	}
	if monitor.ThresholdDays == nil || *monitor.ThresholdDays != thresholdDays {
		t.Errorf("threshold_days = %v, want %d", monitor.ThresholdDays, thresholdDays)
	}

	// 阈值同样是可置空的
	if err := store.UpdateMonitor(db, id, store.MonitorPatch{
		ThresholdDays: store.OptionalInt{Set: true, Value: nil},
	}); err != nil {
		t.Fatalf("置空 threshold_days 失败：%v", err)
	}
	monitor, err = store.GetMonitor(db, id)
	if err != nil {
		t.Fatalf("重新读取监控项失败：%v", err)
	}
	if monitor.ThresholdDays != nil {
		t.Errorf("threshold_days = %v, want nil", *monitor.ThresholdDays)
	}

	// 删除
	removed, err := store.DeleteMonitor(db, id)
	if err != nil {
		t.Fatalf("删除监控项失败：%v", err)
	}
	if !removed {
		t.Fatalf("删除监控项 %d 返回 false", id)
	}
	monitor, err = store.GetMonitor(db, id)
	if err != nil {
		t.Fatalf("重新读取监控项失败：%v", err)
	}
	if monitor != nil {
		t.Errorf("监控项 %d 删除后仍能查到", id)
	}

	// 再删一次应当返回 false 而不是报错
	removed, err = store.DeleteMonitor(db, id)
	if err != nil {
		t.Fatalf("重复删除监控项失败：%v", err)
	}
	if removed {
		t.Errorf("重复删除监控项 %d 返回 true", id)
	}
}

// TestCertificateRecords 证书采集记录的写入与读取，以及 NULL 字段的序列化。
func TestCertificateRecords(t *testing.T) {
	db := newTestDB(t)
	monitorID := insertTestMonitor(t, db, "示例目标", "example.com")

	// 第一条只填必填字段，其余字段保持 NULL
	if _, err := store.InsertCertificate(db, store.CertificateInput{
		MonitorID:      monitorID,
		Fingerprint256: "AA:BB:CC",
	}); err != nil {
		t.Fatalf("写入证书记录失败：%v", err)
	}

	// 第二条字段齐全
	subject := "CN=example.com"
	issuer := "CN=Example CA"
	status := domain.StatusHealthy
	severity := domain.SeverityInfo
	latestID, err := store.InsertCertificate(db, store.CertificateInput{
		MonitorID:       monitorID,
		Fingerprint256:  "DD:EE:FF",
		Subject:         &subject,
		Issuer:          &issuer,
		KeyAlgorithm:    stringPtr("RSA"),
		KeySize:         intPtr(2048),
		ChainLength:     intPtr(3),
		SelfSigned:      intPtr(0),
		ChainTrusted:    intPtr(1),
		HostnameMatches: intPtr(1),
		Status:          &status,
		Severity:        &severity,
		DaysRemaining:   floatPtr(89),
	})
	if err != nil {
		t.Fatalf("写入证书记录失败：%v", err)
	}

	certificates, err := store.ListCertificates(db, monitorID, 10)
	if err != nil {
		t.Fatalf("列出证书记录失败：%v", err)
	}
	if len(certificates) != 2 {
		t.Fatalf("证书记录数量 = %d, want 2", len(certificates))
	}

	// 最近一次采集记录应当是最后写入的那条
	latest, err := store.GetLatestCertificate(db, monitorID)
	if err != nil {
		t.Fatalf("读取最近证书记录失败：%v", err)
	}
	if latest == nil {
		t.Fatalf("最近证书记录不存在")
	}
	if latest.ID != latestID {
		t.Errorf("最近证书记录 ID = %d, want %d", latest.ID, latestID)
	}
	if latest.Fingerprint256 != "DD:EE:FF" {
		t.Errorf("最近证书记录指纹 = %q, want %q", latest.Fingerprint256, "DD:EE:FF")
	}
	if latest.Subject == nil || *latest.Subject != subject {
		t.Errorf("最近证书记录 subject = %v, want %q", latest.Subject, subject)
	}

	// NULL 字段序列化出来是显式的 null，而不是被悄悄省略
	empty := certificates[1]
	if empty.Subject != nil || empty.Issuer != nil || empty.KeySize != nil {
		t.Errorf("未填写的字段应为空指针：%+v", empty)
	}
	encoded, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("序列化证书记录失败：%v", err)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("解析证书记录 JSON 失败：%v", err)
	}
	for _, field := range []string{"subject", "issuer", "key_size", "error", "chain"} {
		value, present := decoded[field]
		if !present {
			t.Errorf("字段 %s 被省略了，应显式输出 null", field)
			continue
		}
		if value != nil {
			t.Errorf("字段 %s = %v, want null", field, value)
		}
	}
}

// TestEventQueries 事件列表的过滤、确认与已通知标记。
func TestEventQueries(t *testing.T) {
	db := newTestDB(t)
	monitorA := insertTestMonitor(t, db, "目标 A", "a.example.com")
	monitorB := insertTestMonitor(t, db, "目标 B", "b.example.com")

	eventA := insertTestEvent(t, db, monitorA, "目标 A 状态变更", domain.SeverityWarning)
	eventB := insertTestEvent(t, db, monitorB, "目标 B 状态变更", domain.SeverityCritical)

	// 全部事件
	events, err := store.ListEvents(db, store.EventQuery{Limit: 100})
	if err != nil {
		t.Fatalf("列出事件失败：%v", err)
	}
	if len(events) != 2 {
		t.Fatalf("事件数量 = %d, want 2", len(events))
	}
	if events[0].MonitorName == nil || *events[0].MonitorName != "目标 B" {
		t.Errorf("事件应带上所属监控项名称：%+v", events[0])
	}

	// 按监控项过滤
	events, err = store.ListEvents(db, store.EventQuery{MonitorID: monitorA, Limit: 100})
	if err != nil {
		t.Fatalf("按监控项过滤事件失败：%v", err)
	}
	if len(events) != 1 {
		t.Fatalf("按监控项过滤后事件数量 = %d, want 1", len(events))
	}
	if events[0].MonitorID != monitorA {
		t.Errorf("过滤后事件 monitor_id = %d, want %d", events[0].MonitorID, monitorA)
	}

	// limit 生效
	events, err = store.ListEvents(db, store.EventQuery{Limit: 1})
	if err != nil {
		t.Fatalf("按 limit 查询事件失败：%v", err)
	}
	if len(events) != 1 {
		t.Errorf("limit=1 时事件数量 = %d, want 1", len(events))
	}

	// 未确认过滤
	events, err = store.ListEvents(db, store.EventQuery{HasAcknowledged: true, Acknowledged: false, Limit: 100})
	if err != nil {
		t.Fatalf("按确认状态过滤事件失败：%v", err)
	}
	if len(events) != 2 {
		t.Fatalf("未确认事件数量 = %d, want 2", len(events))
	}

	// 确认事件
	acknowledged, err := store.AcknowledgeEvent(db, eventA)
	if err != nil {
		t.Fatalf("确认事件失败：%v", err)
	}
	if !acknowledged {
		t.Fatalf("确认事件 %d 返回 false", eventA)
	}

	events, err = store.ListEvents(db, store.EventQuery{HasAcknowledged: true, Acknowledged: true, Limit: 100})
	if err != nil {
		t.Fatalf("按确认状态过滤事件失败：%v", err)
	}
	if len(events) != 1 {
		t.Fatalf("已确认事件数量 = %d, want 1", len(events))
	}
	if events[0].ID != eventA {
		t.Errorf("已确认事件 ID = %d, want %d", events[0].ID, eventA)
	}

	events, err = store.ListEvents(db, store.EventQuery{HasAcknowledged: true, Acknowledged: false, Limit: 100})
	if err != nil {
		t.Fatalf("按确认状态过滤事件失败：%v", err)
	}
	if len(events) != 1 {
		t.Fatalf("未确认事件数量 = %d, want 1", len(events))
	}
	if events[0].ID != eventB {
		t.Errorf("未确认事件 ID = %d, want %d", events[0].ID, eventB)
	}

	// 确认不存在的事件返回 false，而不是报错
	acknowledged, err = store.AcknowledgeEvent(db, 999_999)
	if err != nil {
		t.Fatalf("确认不存在的事件失败：%v", err)
	}
	if acknowledged {
		t.Errorf("确认不存在的事件返回 true")
	}

	// 标记已通知
	if err := store.MarkEventNotified(db, eventB); err != nil {
		t.Fatalf("标记事件已通知失败：%v", err)
	}
	event, err := store.GetEvent(db, eventB)
	if err != nil {
		t.Fatalf("读取事件失败：%v", err)
	}
	if event == nil {
		t.Fatalf("事件 %d 不存在", eventB)
	}
	if event.NotifiedAt == nil {
		t.Errorf("notified_at 未被写入")
	}
	if event.AcknowledgedAt != nil {
		t.Errorf("标记已通知不应顺带确认事件")
	}
}

// TestChannelLifecycle 通知渠道的写入、读取、更新与删除。
func TestChannelLifecycle(t *testing.T) {
	db := newTestDB(t)

	id, err := store.InsertChannel(db, store.ChannelInput{
		Name:        "邮件渠道",
		Type:        domain.ChannelEmail,
		Config:      `{"host":"smtp.example.com"}`,
		Enabled:     1,
		MinSeverity: domain.SeverityWarning,
	})
	if err != nil {
		t.Fatalf("写入通知渠道失败：%v", err)
	}

	channels, err := store.ListChannels(db)
	if err != nil {
		t.Fatalf("列出通知渠道失败：%v", err)
	}
	if len(channels) != 1 {
		t.Fatalf("通知渠道数量 = %d, want 1", len(channels))
	}
	if channels[0].Name != "邮件渠道" || channels[0].Type != domain.ChannelEmail {
		t.Errorf("通知渠道 = %+v, 字段与写入值不一致", channels[0])
	}
	if channels[0].MinSeverity != domain.SeverityWarning {
		t.Errorf("min_severity = %q, want %q", channels[0].MinSeverity, domain.SeverityWarning)
	}

	// 局部更新：只改名字。
	//
	// 回归点：UpdateChannel 拼 UPDATE 语句时，SET 子句必须用 ", " 连接。
	// 早先误用了 joinConditions（" AND " 连接），SQLite 会把整个 SET 表达式
	// 当成一个布尔表达式求值，结果 name 被写成 0（布尔假），真正的值没落库。
	newName := "改名后的渠道"
	if err := store.UpdateChannel(db, id, store.ChannelPatch{Name: &newName}); err != nil {
		t.Fatalf("更新通知渠道失败：%v", err)
	}
	channel, err := store.GetChannel(db, id)
	if err != nil {
		t.Fatalf("读取通知渠道失败：%v", err)
	}
	if channel == nil {
		t.Fatalf("通知渠道 %d 不存在", id)
	}
	if channel.Name != newName {
		t.Errorf("name = %q, want %q", channel.Name, newName)
	}
	// 没被点名的字段不受影响
	if channel.Type != domain.ChannelEmail || channel.MinSeverity != domain.SeverityWarning {
		t.Errorf("只改名字时其它字段被改动：%+v", channel)
	}
	if channel.Config != `{"host":"smtp.example.com"}` {
		t.Errorf("只改名字时 config 被改动：%q", channel.Config)
	}

	// 关闭渠道。
	enabled := 0
	if err := store.UpdateChannel(db, id, store.ChannelPatch{Enabled: &enabled}); err != nil {
		t.Fatalf("更新通知渠道失败：%v", err)
	}
	channel, err = store.GetChannel(db, id)
	if err != nil {
		t.Fatalf("读取通知渠道失败：%v", err)
	}
	if channel.Enabled != 0 {
		t.Errorf("enabled = %d, want 0", channel.Enabled)
	}

	// 删除
	removed, err := store.DeleteChannel(db, id)
	if err != nil {
		t.Fatalf("删除通知渠道失败：%v", err)
	}
	if !removed {
		t.Fatalf("删除通知渠道 %d 返回 false", id)
	}
	removed, err = store.DeleteChannel(db, id)
	if err != nil {
		t.Fatalf("重复删除通知渠道失败：%v", err)
	}
	if removed {
		t.Errorf("重复删除通知渠道 %d 返回 true", id)
	}
}

// TestCleanupOldData 保留策略会删掉过期行。
func TestCleanupOldData(t *testing.T) {
	db := newTestDB(t)
	monitorID := insertTestMonitor(t, db, "示例目标", "example.com")
	channelID := insertTestChannel(t, db, "邮件渠道")

	// 每张表各准备一条过期与一条未过期
	insertCertificateAt(t, db, monitorID, isoDaysAgo(200))
	insertCertificateAt(t, db, monitorID, isoDaysAgo(10))
	insertEventAt(t, db, monitorID, isoDaysAgo(120))
	insertEventAt(t, db, monitorID, isoDaysAgo(10))
	insertNotificationLogAt(t, db, channelID, isoDaysAgo(40))
	insertNotificationLogAt(t, db, channelID, isoDaysAgo(5))

	result, err := store.CleanupOldData(db, store.RetentionOptions{
		CertificatesDays:     180,
		EventsDays:           90,
		NotificationLogsDays: 30,
	})
	if err != nil {
		t.Fatalf("清理过期数据失败：%v", err)
	}
	if result.Certificates != 1 {
		t.Errorf("清理的证书记录数 = %d, want 1", result.Certificates)
	}
	if result.Events != 1 {
		t.Errorf("清理的事件数 = %d, want 1", result.Events)
	}
	if result.NotificationLogs != 1 {
		t.Errorf("清理的推送日志数 = %d, want 1", result.NotificationLogs)
	}

	if count := countRows(t, db, "certificates"); count != 1 {
		t.Errorf("剩余证书记录数 = %d, want 1", count)
	}
	if count := countRows(t, db, "events"); count != 1 {
		t.Errorf("剩余事件数 = %d, want 1", count)
	}
	if count := countRows(t, db, "notification_logs"); count != 1 {
		t.Errorf("剩余推送日志数 = %d, want 1", count)
	}
}

// TestCleanupOldDataKeepsEverything 天数为 0 或负数时不清理。
func TestCleanupOldDataKeepsEverything(t *testing.T) {
	db := newTestDB(t)
	monitorID := insertTestMonitor(t, db, "示例目标", "example.com")
	channelID := insertTestChannel(t, db, "邮件渠道")

	insertCertificateAt(t, db, monitorID, isoDaysAgo(2000))
	insertEventAt(t, db, monitorID, isoDaysAgo(2000))
	insertNotificationLogAt(t, db, channelID, isoDaysAgo(2000))

	cases := []store.RetentionOptions{
		{CertificatesDays: 0, EventsDays: 0, NotificationLogsDays: 0},
		{CertificatesDays: -1, EventsDays: -5, NotificationLogsDays: -30},
	}
	for _, options := range cases {
		result, err := store.CleanupOldData(db, options)
		if err != nil {
			t.Fatalf("清理过期数据失败：%v", err)
		}
		if result.Certificates != 0 || result.Events != 0 || result.NotificationLogs != 0 {
			t.Errorf("保留全部时不应删除任何行：%+v", result)
		}
	}

	if count := countRows(t, db, "certificates"); count != 1 {
		t.Errorf("剩余证书记录数 = %d, want 1", count)
	}
	if count := countRows(t, db, "events"); count != 1 {
		t.Errorf("剩余事件数 = %d, want 1", count)
	}
	if count := countRows(t, db, "notification_logs"); count != 1 {
		t.Errorf("剩余推送日志数 = %d, want 1", count)
	}
}

// TestRetentionCutoff 截止时间按天数换算。
func TestRetentionCutoff(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		// days 保留天数
		days int
		// want 期望的截止时间
		want string
	}{
		{days: 1, want: "2025-12-31T00:00:00.000Z"},
		{days: 180, want: "2025-07-05T00:00:00.000Z"},
	}
	for _, test := range cases {
		got := store.RetentionCutoff(test.days, now)
		if got != test.want {
			t.Errorf("RetentionCutoff(%d) = %q, want %q", test.days, got, test.want)
		}
	}
}

// TestRenderMetrics Prometheus 文本曝光格式的渲染结果。
func TestRenderMetrics(t *testing.T) {
	db := newTestDB(t)
	monitorID := insertTestMonitor(t, db, "示例目标", "example.com")

	// 回写一次检测结论，让指标里有状态与剩余天数
	if err := store.SaveCheckResult(db, monitorID, store.CheckResultFields{
		CurrentStatus:    domain.StatusHealthy,
		CurrentSeverity:  domain.SeverityInfo,
		CurrentExpiresAt: stringPtr("2026-04-01T00:00:00.000Z"),
		DaysRemaining:    floatPtr(90),
		LastCheckedAt:    "2026-01-01T00:00:00.000Z",
		NextCheckAt:      "2026-01-02T00:00:00.000Z",
	}); err != nil {
		t.Fatalf("回写检测结论失败：%v", err)
	}

	content, err := store.RenderMetrics(db)
	if err != nil {
		t.Fatalf("渲染指标失败：%v", err)
	}

	// HELP 与 TYPE 头
	for _, want := range []string{
		"# HELP cert_monitors 监控目标总数",
		"# TYPE cert_monitors gauge",
		"# HELP cert_monitors_by_status 按当前状态统计的监控目标数",
		"# TYPE cert_monitors_by_status gauge",
		"# TYPE cert_status gauge",
		"# TYPE cert_severity gauge",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("指标输出缺少 %q", want)
		}
	}

	// 样本值
	if !strings.Contains(content, "cert_monitors 1\n") {
		t.Errorf("指标输出缺少监控总数样本：\n%s", content)
	}
	if !strings.Contains(content, `cert_monitors_by_status{status="healthy"} 1`) {
		t.Errorf("指标输出缺少按状态统计的样本：\n%s", content)
	}
	if !strings.Contains(content, `cert_monitors_by_status{status="expired"} 0`) {
		t.Errorf("指标输出缺少未命中状态的样本：\n%s", content)
	}

	// one-hot：当前状态记 1，其余记 0
	if !strings.Contains(content, `status="healthy"} 1`) {
		t.Errorf("指标输出缺少 one-hot 命中样本：\n%s", content)
	}
	if !strings.Contains(content, `status="expired"} 0`) {
		t.Errorf("指标输出缺少 one-hot 未命中样本：\n%s", content)
	}
	if !strings.Contains(content, `severity="info"} 1`) {
		t.Errorf("指标输出缺少严重级别 one-hot 样本：\n%s", content)
	}
}

// insertTestMonitor 写入一个最小的监控项，返回它的 ID。
func insertTestMonitor(t *testing.T, db *store.DB, name string, host string) int64 {
	t.Helper()

	id, err := store.InsertMonitor(db, store.MonitorInput{
		Name:             name,
		Host:             host,
		Port:             443,
		CheckType:        "tls",
		FrequencyMinutes: 1440,
		Enabled:          1,
	})
	if err != nil {
		t.Fatalf("写入监控项失败：%v", err)
	}
	return id
}

// insertTestChannel 写入一个最小的通知渠道，返回它的 ID。
func insertTestChannel(t *testing.T, db *store.DB, name string) int64 {
	t.Helper()

	id, err := store.InsertChannel(db, store.ChannelInput{
		Name:        name,
		Type:        domain.ChannelWebhook,
		Config:      `{"url":"https://example.com/hook"}`,
		Enabled:     1,
		MinSeverity: domain.SeverityInfo,
	})
	if err != nil {
		t.Fatalf("写入通知渠道失败：%v", err)
	}
	return id
}

// insertTestEvent 写入一条事件，返回它的 ID。
func insertTestEvent(t *testing.T, db *store.DB, monitorID int64, title string, severity domain.Severity) int64 {
	t.Helper()

	id, err := store.InsertEvent(db, store.EventInput{
		MonitorID: monitorID,
		Type:      domain.EventStatusChanged,
		Severity:  severity,
		Title:     title,
	})
	if err != nil {
		t.Fatalf("写入事件失败：%v", err)
	}
	return id
}

// insertCertificateAt 写入一条指定采集时间的证书记录。
func insertCertificateAt(t *testing.T, db *store.DB, monitorID int64, fetchedAt string) {
	t.Helper()

	if _, err := db.Exec(
		"INSERT INTO certificates (monitor_id, fingerprint256, fetched_at) VALUES (?, ?, ?)",
		monitorID, "fp-"+fetchedAt, fetchedAt,
	); err != nil {
		t.Fatalf("写入证书记录失败：%v", err)
	}
}

// insertEventAt 写入一条指定创建时间的事件。
func insertEventAt(t *testing.T, db *store.DB, monitorID int64, createdAt string) {
	t.Helper()

	if _, err := db.Exec(
		"INSERT INTO events (monitor_id, type, severity, title, created_at) VALUES (?, ?, ?, ?, ?)",
		monitorID, string(domain.EventStatusChanged), string(domain.SeverityWarning), "示例事件", createdAt,
	); err != nil {
		t.Fatalf("写入事件失败：%v", err)
	}
}

// insertNotificationLogAt 写入一条指定创建时间的推送日志。
func insertNotificationLogAt(t *testing.T, db *store.DB, channelID int64, createdAt string) {
	t.Helper()

	if _, err := db.Exec(
		"INSERT INTO notification_logs (channel_id, event_id, status, error, created_at) VALUES (?, ?, ?, ?, ?)",
		channelID, nil, store.NotificationSent, nil, createdAt,
	); err != nil {
		t.Fatalf("写入推送日志失败：%v", err)
	}
}

// countRows 统计指定表的行数。
func countRows(t *testing.T, db *store.DB, table string) int {
	t.Helper()

	var count int
	query := fmt.Sprintf("SELECT COUNT(*) AS count FROM %s", table)
	if err := db.QueryRow(query).Scan(&count); err != nil {
		t.Fatalf("统计表 %s 失败：%v", table, err)
	}
	return count
}

// isoDaysAgo n 天前的 ISO 时间串。
func isoDaysAgo(days int) string {
	return time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour).Format(store.ISOLayout)
}

// intPtr 返回指向给定值的指针。
func intPtr(value int) *int {
	return &value
}

// stringPtr 返回指向给定字符串的指针。
func stringPtr(value string) *string {
	return &value
}

// floatPtr 返回指向给定浮点值的指针。
func floatPtr(value float64) *float64 {
	return &value
}
