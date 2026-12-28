package store

import "database/sql"

// Migrations 数据库迁移脚本，按序号顺序执行。
//
// 新增变更时在数组末尾追加，不要修改已有项。
// 内容与 TypeScript 版的 schema.ts 保持一致，旧的数据库文件可直接复用。
var Migrations = []string{
	`
  CREATE TABLE IF NOT EXISTS monitors (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    name              TEXT    NOT NULL,
    host              TEXT    NOT NULL,
    port              INTEGER NOT NULL DEFAULT 443,
    sni               TEXT,
    resolve_ip        TEXT,
    check_type        TEXT    NOT NULL DEFAULT 'tls',
    frequency_minutes INTEGER NOT NULL DEFAULT 1440,
    threshold_days    INTEGER,
    enabled           INTEGER NOT NULL DEFAULT 1,
    current_status    TEXT,
    current_severity  TEXT,
    current_expires_at TEXT,
    days_remaining    REAL,
    fingerprint256    TEXT,
    last_checked_at   TEXT,
    next_check_at     TEXT,
    last_error        TEXT,
    created_at        TEXT    NOT NULL,
    updated_at        TEXT    NOT NULL
  );
  CREATE INDEX IF NOT EXISTS idx_monitors_due ON monitors(enabled, next_check_at);
  `,
	`
  CREATE TABLE IF NOT EXISTS certificates (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    monitor_id          INTEGER NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
    fingerprint256      TEXT    NOT NULL,
    subject             TEXT,
    issuer              TEXT,
    serial_number       TEXT,
    san                 TEXT,
    valid_from          TEXT,
    valid_to            TEXT,
    days_remaining      REAL,
    key_algorithm       TEXT,
    key_size            INTEGER,
    signature_algorithm TEXT,
    protocol            TEXT,
    chain_length        INTEGER,
    self_signed         INTEGER,
    chain_trusted       INTEGER,
    hostname_matches    INTEGER,
    status              TEXT,
    severity            TEXT,
    error               TEXT,
    fetched_at          TEXT    NOT NULL
  );
  CREATE INDEX IF NOT EXISTS idx_certificates_monitor
    ON certificates(monitor_id, fetched_at DESC);
  `,
	`
  CREATE TABLE IF NOT EXISTS events (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    monitor_id      INTEGER NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
    type            TEXT    NOT NULL,
    from_status     TEXT,
    to_status       TEXT,
    severity        TEXT    NOT NULL,
    title           TEXT    NOT NULL,
    message         TEXT,
    fingerprint256  TEXT,
    expires_at      TEXT,
    days_remaining  REAL,
    acknowledged_at TEXT,
    notified_at     TEXT,
    created_at      TEXT    NOT NULL
  );
  CREATE INDEX IF NOT EXISTS idx_events_created ON events(created_at DESC);
  CREATE INDEX IF NOT EXISTS idx_events_monitor ON events(monitor_id, created_at DESC);
  `,
	`
  CREATE TABLE IF NOT EXISTS channels (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    name         TEXT    NOT NULL,
    type         TEXT    NOT NULL,
    config       TEXT    NOT NULL,
    enabled      INTEGER NOT NULL DEFAULT 1,
    min_severity TEXT    NOT NULL DEFAULT 'info',
    created_at   TEXT    NOT NULL,
    updated_at   TEXT    NOT NULL
  );
  `,
	`
  CREATE TABLE IF NOT EXISTS notification_logs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    channel_id INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    event_id   INTEGER REFERENCES events(id) ON DELETE CASCADE,
    status     TEXT    NOT NULL,
    error      TEXT,
    created_at TEXT    NOT NULL
  );
  CREATE INDEX IF NOT EXISTS idx_notification_logs_event
    ON notification_logs(event_id);
  `,
	// 记录当前命中的到期预警档位，用于识别“档位推进”这类需要单独提醒的变化
	`ALTER TABLE monitors ADD COLUMN current_tier INTEGER;`,
	// 保存完整证书链信息（主体/颁发者序列），供详情页可视化展示
	`ALTER TABLE certificates ADD COLUMN chain TEXT;`,
	// 手动到期提醒（check_type = manual）的到期时间，与证书探测结果解耦
	`ALTER TABLE monitors ADD COLUMN manual_expires_at TEXT;`,
}

// Migrate 按序执行迁移，已应用的版本跳过。
func Migrate(db *DB) error {
	if _, err := db.Exec(`
    CREATE TABLE IF NOT EXISTS schema_migrations (
      version    INTEGER PRIMARY KEY,
      applied_at TEXT NOT NULL
    );
  `); err != nil {
		return err
	}

	var current int
	// 表刚建好时 MAX(version) 返回 NULL，这里用可空类型接住。
	var maxVersion sql.NullInt64
	if err := db.QueryRow("SELECT MAX(version) AS version FROM schema_migrations").Scan(&maxVersion); err != nil {
		return err
	}
	if maxVersion.Valid {
		current = int(maxVersion.Int64)
	}

	for index, sqlText := range Migrations {
		version := index + 1
		if version <= current {
			continue
		}
		err := db.InTransaction(func(tx Execer) error {
			if _, err := tx.Exec(sqlText); err != nil {
				return err
			}
			_, err := tx.Exec(
				"INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)",
				version, NowISO(),
			)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}
