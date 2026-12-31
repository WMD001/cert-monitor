// Package config 负责读取并合并全局配置。
//
// 配置优先级（由低到高）：内置默认值 < cert-monitor.yml < MON_* 环境变量。
// 配置文件与环境变量中的名称统一使用 mon 前缀，避免与系统或其他应用的同名变量冲突。
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// ConfigFileName 默认配置文件名，位于应用目录下。
	ConfigFileName = "cert-monitor.yml"
	// EnvPrefix 所有配置环境变量的统一前缀。
	EnvPrefix = "MON_"
)

// Scheduler 调度相关参数。
type Scheduler struct {
	// TickMs 调度器扫描间隔（毫秒）
	TickMs int
	// Concurrency 单次并发检测上限
	Concurrency int
	// TimeoutMs 单个目标 TLS 握手超时（毫秒）
	TimeoutMs int
	// JitterRatio 抖动比例，避免所有目标在同一秒集中检测
	JitterRatio float64
}

// Defaults 新建监控项时使用的默认值。
type Defaults struct {
	// Port 默认端口
	Port int
	// FrequencyMinutes 默认检查周期（分钟）
	FrequencyMinutes int
	// Thresholds 默认到期预警档位（天），从大到小
	Thresholds []int
}

// Security 安全相关开关。
type Security struct {
	// AllowPrivateTargets 是否允许检测内网/私网地址
	AllowPrivateTargets bool
	// CorsOrigins 允许跨域访问的来源白名单，空表示完全关闭
	CorsOrigins []string
}

// Retention 历史数据保留策略。
type Retention struct {
	CertificatesDays     int
	EventsDays           int
	NotificationLogsDays int
	// CleanupIntervalMs 清理任务的执行间隔（毫秒）
	CleanupIntervalMs int
}

// Notifier 通知发送相关参数。
type Notifier struct {
	// EmailTimeoutMs 邮件渠道的连接与收发超时
	EmailTimeoutMs int
}

// Config 全局配置。
type Config struct {
	// ConfigFile 实际加载的配置文件路径，空表示仅使用内置默认值
	ConfigFile string
	// Host 监听地址，默认仅本机
	Host string
	// Port 监听端口
	Port int
	// DataDir 数据目录
	DataDir string
	// DBPath SQLite 文件路径
	DBPath string
	// WebDist 前端构建产物目录，存在时由后端直接托管
	WebDist string
	// BaseURL 对外可访问的站点根地址，用于在通知消息里附带回到面板的链接
	BaseURL string
	// LogLevel 日志级别
	LogLevel string
	// LogFile 运行日志文件路径；为空表示不写文件
	LogFile string
	// LogMaxSizeMB 单个日志文件大小上限（MB），超过后轮转
	LogMaxSizeMB int
	// LogMaxBackups 日志文件保留的历史份数（.1 ~ .N）
	LogMaxBackups int
	// BackupKeep 备份脚本保留的快照份数
	BackupKeep int

	Scheduler Scheduler
	Defaults  Defaults
	Security  Security
	Retention Retention
	Notifier  Notifier
}

// Get 返回全局配置（每次调用重新读取，方便测试时切换）。
// 配置文件解析失败时忽略错误并返回内置默认值，供仅依赖环境变量的场景使用。
func Get() *Config {
	cfg, err := Load("")
	if err != nil {
		return defaults()
	}
	return cfg
}

// Load 按「内置默认值 → YAML 配置文件 → MON_* 环境变量」的顺序加载配置。
// configPath 为空时按默认规则查找应用目录下的 cert-monitor.yml；文件不存在不视为错误。
// 配置中的相对路径一律相对配置文件所在目录（即应用目录）解析，与启动时的工作目录无关。
func Load(configPath string) (*Config, error) {
	cfg := defaults()
	baseDir := ""
	if configPath == "" {
		configPath = resolveConfigFile()
	}
	if configPath != "" {
		values, err := readYAML(configPath)
		if err != nil {
			return nil, err
		}
		cfg.ConfigFile = configPath
		baseDir = filepath.Dir(configPath)
		// 未显式指定数据目录时，默认放在配置文件所在目录下
		cfg.DataDir = filepath.Join(baseDir, "data")
		applyValues(cfg, values)
	}
	applyEnv(cfg)

	if baseDir == "" {
		baseDir = findRepoRoot()
	}
	if cfg.DataDir == "" {
		cfg.DataDir = filepath.Join(baseDir, "data")
	}
	if cfg.DBPath == "" {
		cfg.DBPath = filepath.Join(cfg.DataDir, "cert-monitor.db")
	}
	if cfg.WebDist == "" {
		cfg.WebDist = filepath.Join(baseDir, "web", "dist")
	}
	cfg.DataDir = resolvePath(cfg.DataDir, baseDir)
	cfg.DBPath = resolvePath(cfg.DBPath, baseDir)
	cfg.WebDist = resolvePath(cfg.WebDist, baseDir)
	// 日志文件默认放在数据目录的 logs 子目录；显式配置 off / none 可关闭文件输出
	switch strings.ToLower(strings.TrimSpace(cfg.LogFile)) {
	case "":
		cfg.LogFile = filepath.Join(cfg.DataDir, "logs", "cert-monitor.log")
	case "off", "none":
		cfg.LogFile = ""
	default:
		cfg.LogFile = resolvePath(cfg.LogFile, baseDir)
	}
	return cfg, nil
}

// defaults 返回内置默认配置。
func defaults() *Config {
	return &Config{
		Host:          "127.0.0.1",
		Port:          7071,
		BaseURL:       "",
		LogLevel:      "info",
		LogMaxSizeMB:  10,
		LogMaxBackups: 5,
		BackupKeep:    14,

		Scheduler: Scheduler{
			TickMs:      30_000,
			Concurrency: 10,
			TimeoutMs:   10_000,
			JitterRatio: 0.1,
		},
		Defaults: Defaults{
			Port:             443,
			FrequencyMinutes: 1440,
			Thresholds:       []int{30, 15, 7, 3},
		},
		Security: Security{
			AllowPrivateTargets: true,
		},
		Retention: Retention{
			CertificatesDays:     180,
			EventsDays:           90,
			NotificationLogsDays: 30,
			CleanupIntervalMs:    6 * 3_600_000,
		},
		Notifier: Notifier{
			EmailTimeoutMs: 15_000,
		},
	}
}

// readYAML 读取配置文件并展平成 mon_* 键值对。
// 同时兼容扁平键（mon_port: 7071）与嵌套键（mon: { port: 7071 }）。
func readYAML(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("解析配置文件 %s 失败：%w", path, err)
	}
	result := map[string]string{}
	for key, value := range doc {
		if key == "mon" {
			if nested, ok := value.(map[string]any); ok {
				for subKey, subValue := range nested {
					result["mon_"+subKey] = stringify(subValue)
				}
			}
			continue
		}
		if strings.HasPrefix(key, "mon_") {
			result[key] = stringify(value)
		}
	}
	return result, nil
}

// stringify 把 YAML 标量或列表转成统一字符串表示。
func stringify(value any) string {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if s := stringify(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ",")
	default:
		return fmt.Sprint(v)
	}
}

// applyValues 把配置键值对应用到 Config，未知键与非法值忽略。
func applyValues(cfg *Config, values map[string]string) {
	for key, value := range values {
		applyValue(cfg, key, value)
	}
}

// applyEnv 用 MON_* 环境变量覆盖配置文件中的同名项（mon_port ↔ MON_PORT）。
func applyEnv(cfg *Config) {
	for _, key := range configKeys {
		if raw, ok := os.LookupEnv(strings.ToUpper(key)); ok && raw != "" {
			applyValue(cfg, key, raw)
		}
	}
}

// configKeys 列出所有受支持的配置键（不含 mon_ 前缀）。
var configKeys = []string{
	"mon_host", "mon_port", "mon_data_dir", "mon_db_path", "mon_web_dist",
	"mon_base_url", "mon_log_level", "mon_log_file", "mon_log_max_size_mb", "mon_log_max_backups",
	"mon_backup_keep",
	"mon_scheduler_tick_ms", "mon_check_concurrency", "mon_check_timeout_ms",
	"mon_default_port", "mon_default_frequency_minutes",
	"mon_allow_private_targets", "mon_cors_origins",
	"mon_retention_certificates_days", "mon_retention_events_days",
	"mon_retention_notification_logs_days", "mon_retention_cleanup_interval_ms",
	"mon_email_timeout_ms",
}

func applyValue(cfg *Config, key string, raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	switch key {
	case "mon_host":
		cfg.Host = raw
	case "mon_port":
		cfg.Port = parseInt(raw, cfg.Port)
	case "mon_data_dir":
		cfg.DataDir = raw
	case "mon_db_path":
		cfg.DBPath = raw
	case "mon_web_dist":
		cfg.WebDist = raw
	case "mon_base_url":
		cfg.BaseURL = raw
	case "mon_log_level":
		cfg.LogLevel = raw
	case "mon_log_file":
		cfg.LogFile = raw
	case "mon_log_max_size_mb":
		cfg.LogMaxSizeMB = parseInt(raw, cfg.LogMaxSizeMB)
	case "mon_log_max_backups":
		cfg.LogMaxBackups = parseInt(raw, cfg.LogMaxBackups)
	case "mon_backup_keep":
		cfg.BackupKeep = parseInt(raw, cfg.BackupKeep)
	case "mon_scheduler_tick_ms":
		cfg.Scheduler.TickMs = parseInt(raw, cfg.Scheduler.TickMs)
	case "mon_check_concurrency":
		cfg.Scheduler.Concurrency = parseInt(raw, cfg.Scheduler.Concurrency)
	case "mon_check_timeout_ms":
		cfg.Scheduler.TimeoutMs = parseInt(raw, cfg.Scheduler.TimeoutMs)
	case "mon_default_port":
		cfg.Defaults.Port = parseInt(raw, cfg.Defaults.Port)
	case "mon_default_frequency_minutes":
		cfg.Defaults.FrequencyMinutes = parseInt(raw, cfg.Defaults.FrequencyMinutes)
	case "mon_allow_private_targets":
		cfg.Security.AllowPrivateTargets = parseBool(raw, cfg.Security.AllowPrivateTargets)
	case "mon_cors_origins":
		cfg.Security.CorsOrigins = splitList(raw)
	case "mon_retention_certificates_days":
		cfg.Retention.CertificatesDays = parseInt(raw, cfg.Retention.CertificatesDays)
	case "mon_retention_events_days":
		cfg.Retention.EventsDays = parseInt(raw, cfg.Retention.EventsDays)
	case "mon_retention_notification_logs_days":
		cfg.Retention.NotificationLogsDays = parseInt(raw, cfg.Retention.NotificationLogsDays)
	case "mon_retention_cleanup_interval_ms":
		cfg.Retention.CleanupIntervalMs = parseInt(raw, cfg.Retention.CleanupIntervalMs)
	case "mon_email_timeout_ms":
		cfg.Notifier.EmailTimeoutMs = parseInt(raw, cfg.Notifier.EmailTimeoutMs)
	}
}

func parseInt(raw string, fallback int) int {
	parsed, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	return parsed
}

func parseBool(raw string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true":
		return true
	case "0", "false":
		return false
	}
	return fallback
}

// splitList 逗号分隔的字符串去空白后拆成列表，空项丢弃。
func splitList(raw string) []string {
	if raw == "" {
		return nil
	}
	items := []string{}
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			items = append(items, trimmed)
		}
	}
	return items
}

// resolvePath 把相对路径转成基于 baseDir 的绝对路径；绝对路径只做规范化。
func resolvePath(path, baseDir string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	abs, err := filepath.Abs(filepath.Join(baseDir, path))
	if err != nil {
		return path
	}
	return abs
}

// resolveConfigFile 按以下顺序查找默认配置文件：
// MON_CONFIG_FILE -> 当前工作目录 -> 可执行文件所在目录及其上级。
func resolveConfigFile() string {
	if explicit := os.Getenv(EnvPrefix + "CONFIG_FILE"); explicit != "" {
		wd, err := os.Getwd()
		if err != nil {
			wd = "."
		}
		return resolvePath(explicit, wd)
	}
	if wd, err := os.Getwd(); err == nil {
		if candidate := filepath.Join(wd, ConfigFileName); fileExists(candidate) {
			return candidate
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for i := 0; i < 4; i++ {
			candidate := filepath.Join(dir, ConfigFileName)
			if fileExists(candidate) {
				return candidate
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// findRepoRoot 定位仓库根目录。
//
// 依次尝试：MON_REPO_ROOT 环境变量 -> 可执行文件所在目录往上找 -> 当前工作目录往上找。
// 判据是根目录下存在 web/ 目录（server/ 里没有）。
func findRepoRoot() string {
	if explicit := os.Getenv(EnvPrefix + "REPO_ROOT"); explicit != "" {
		wd, err := os.Getwd()
		if err != nil {
			wd = "."
		}
		return resolvePath(explicit, wd)
	}

	if exe, err := os.Executable(); err == nil {
		if root := searchUp(filepath.Dir(exe)); root != "" {
			return root
		}
	}
	if wd, err := os.Getwd(); err == nil {
		if root := searchUp(wd); root != "" {
			return root
		}
	}
	return "."
}

// searchUp 从 dir 逐级向上找仓库根目录，最多找 6 层。
func searchUp(dir string) string {
	current := dir
	for i := 0; i < 6; i++ {
		if info, err := os.Stat(filepath.Join(current, "web")); err == nil && info.IsDir() {
			return current
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return ""
}
