package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range append([]string{"MON_CONFIG_FILE", "MON_REPO_ROOT"}, configKeys...) {
		t.Setenv(strings.ToUpper(key), "")
		os.Unsetenv(strings.ToUpper(key))
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ConfigFileName)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDefaults(t *testing.T) {
	clearConfigEnv(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "127.0.0.1" || cfg.Port != 7071 || cfg.LogLevel != "info" {
		t.Fatalf("监听默认值不符：%+v", cfg)
	}
	if cfg.Defaults.Port != 443 || cfg.Scheduler.TickMs != 30_000 || cfg.Notifier.EmailTimeoutMs != 15_000 {
		t.Fatalf("其他默认值不符：%+v", cfg)
	}
	if !cfg.Security.AllowPrivateTargets || cfg.Retention.CertificatesDays != 180 {
		t.Fatalf("安全/保留默认值不符：%+v", cfg)
	}
	if cfg.ConfigFile != "" {
		t.Fatalf("未指定配置文件时应为空，实际：%s", cfg.ConfigFile)
	}
	if cfg.BackupKeep != 14 {
		t.Fatalf("备份保留份数默认应为 14，实际：%d", cfg.BackupKeep)
	}
}

func TestYAML覆盖默认值(t *testing.T) {
	clearConfigEnv(t)
	path := writeConfig(t, `
mon_host: 0.0.0.0
mon_port: 8080
mon_log_level: warn
mon_allow_private_targets: false
mon_cors_origins: "https://a.example, https://b.example"
mon_retention_events_days: 45
mon_email_timeout_ms: 2000
mon_backup_keep: 30
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "0.0.0.0" || cfg.Port != 8080 || cfg.LogLevel != "warn" {
		t.Fatalf("YAML 覆盖失败：%+v", cfg)
	}
	if cfg.Security.AllowPrivateTargets || cfg.Notifier.EmailTimeoutMs != 2000 || cfg.Retention.EventsDays != 45 || cfg.BackupKeep != 30 {
		t.Fatalf("YAML 覆盖其他字段失败：%+v", cfg)
	}
	if !reflect.DeepEqual(cfg.Security.CorsOrigins, []string{"https://a.example", "https://b.example"}) {
		t.Fatalf("CORS 列表解析失败：%v", cfg.Security.CorsOrigins)
	}
	wantDataDir := filepath.Join(filepath.Dir(path), "data")
	if cfg.DataDir != wantDataDir {
		t.Fatalf("默认数据目录应位于配置文件旁：%s，实际 %s", wantDataDir, cfg.DataDir)
	}
	if cfg.DBPath != filepath.Join(wantDataDir, "cert-monitor.db") {
		t.Fatalf("数据库路径未跟随数据目录：%s", cfg.DBPath)
	}
}

func Test嵌套YAML与环境变量优先级(t *testing.T) {
	clearConfigEnv(t)
	path := writeConfig(t, `
mon:
  host: 10.0.0.2
  port: 9000
  retention:
    - 10
`)
	// 嵌套 map 展开；列表形式仅做展平，未知键被忽略
	t.Setenv("MON_PORT", "7072")
	t.Setenv("MON_RETENTION_EVENTS_DAYS", "60")
	t.Setenv("MON_BACKUP_KEEP", "7")
	t.Setenv("PORT", "1111") // 无前缀变量不应生效
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "10.0.0.2" {
		t.Fatalf("嵌套 YAML 未生效：%s", cfg.Host)
	}
	if cfg.Port != 7072 {
		t.Fatalf("MON_PORT 未覆盖 YAML：%d", cfg.Port)
	}
	if cfg.Retention.EventsDays != 60 {
		t.Fatalf("MON_RETENTION_EVENTS_DAYS 未覆盖默认值：%d", cfg.Retention.EventsDays)
	}
	if cfg.BackupKeep != 7 {
		t.Fatalf("MON_BACKUP_KEEP 未覆盖默认值：%d", cfg.BackupKeep)
	}
}

func TestMON_CONFIG_FILE指定路径(t *testing.T) {
	clearConfigEnv(t)
	path := writeConfig(t, "mon_port: 8123\n")
	t.Setenv("MON_CONFIG_FILE", path)
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigFile != path || cfg.Port != 8123 {
		t.Fatalf("MON_CONFIG_FILE 未生效：%+v", cfg)
	}
}

func Test非法YAML报错(t *testing.T) {
	clearConfigEnv(t)
	path := writeConfig(t, "mon_port: [unclosed\n")
	if _, err := Load(path); err == nil {
		t.Fatal("非法 YAML 应返回错误")
	}
}

func Test相对数据目录相对配置文件解析(t *testing.T) {
	clearConfigEnv(t)
	path := writeConfig(t, "mon_data_dir: data\nmon_db_path: data/cert-monitor.db\n")
	appDir := filepath.Dir(path)

	// 从与配置文件无关的目录启动，相对路径仍应落在应用目录内
	other := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(other); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	wantData := filepath.Join(appDir, "data")
	if cfg.DataDir != wantData {
		t.Fatalf("相对数据目录应相对配置文件解析：期望 %s，实际 %s", wantData, cfg.DataDir)
	}
	wantDB := filepath.Join(wantData, "cert-monitor.db")
	if cfg.DBPath != wantDB {
		t.Fatalf("相对数据库路径应相对配置文件解析：期望 %s，实际 %s", wantDB, cfg.DBPath)
	}
	if strings.HasPrefix(cfg.DataDir, other) {
		t.Fatalf("数据目录落在了工作目录而非应用目录：%s", cfg.DataDir)
	}
}

// TestLogFileConfig 日志文件默认值、相对路径与显式关闭。
func TestLogFileConfig(t *testing.T) {
	clearConfigEnv(t)

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LogMaxSizeMB != 10 || cfg.LogMaxBackups != 5 {
		t.Fatalf("日志轮转默认值不符：size=%d backups=%d", cfg.LogMaxSizeMB, cfg.LogMaxBackups)
	}
	wantDefault := filepath.Join(cfg.DataDir, "logs", "cert-monitor.log")
	if cfg.LogFile != wantDefault {
		t.Fatalf("默认日志文件 = %s, want %s", cfg.LogFile, wantDefault)
	}

	path := writeConfig(t, "mon_log_file: logs/custom.log\nmon_log_max_size_mb: 20\nmon_log_max_backups: 3\n")
	custom, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	wantCustom := filepath.Join(filepath.Dir(path), "logs", "custom.log")
	if custom.LogFile != wantCustom {
		t.Fatalf("自定义日志文件 = %s, want %s", custom.LogFile, wantCustom)
	}
	if custom.LogMaxSizeMB != 20 || custom.LogMaxBackups != 3 {
		t.Fatalf("日志轮转配置未生效：size=%d backups=%d", custom.LogMaxSizeMB, custom.LogMaxBackups)
	}

	offPath := writeConfig(t, "mon_log_file: off\n")
	off, err := Load(offPath)
	if err != nil {
		t.Fatal(err)
	}
	if off.LogFile != "" {
		t.Fatalf("mon_log_file=off 应关闭文件输出，实际：%s", off.LogFile)
	}
}
