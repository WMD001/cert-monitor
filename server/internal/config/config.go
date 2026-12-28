// Package config 负责读取环境变量并给出全局配置。
//
// 配置项与 TypeScript 版保持一一对应（见 README 的「环境变量」表），
// 这样换后端不用改部署脚本与 systemd 的 env 文件。
package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	// CorsOrigins 允许跨域访问的来源白名单，空表示完全关闭跨域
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
	// EmailTimeoutMs 邮件渠道的连接与收发超时（毫秒）
	EmailTimeoutMs int
}

// Config 全局配置。
type Config struct {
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

	Scheduler Scheduler
	Defaults  Defaults
	Security  Security
	Retention Retention
	Notifier  Notifier
}

// Get 返回全局配置（每次调用重新读取环境变量，方便测试时切换）。
func Get() *Config {
	repoRoot := findRepoRoot()

	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = filepath.Join(repoRoot, "data")
	}
	dataDir = resolvePath(dataDir)

	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = filepath.Join(dataDir, "cert-monitor.db")
	}
	dbPath = resolvePath(dbPath)

	webDist := os.Getenv("WEB_DIST")
	if webDist == "" {
		webDist = filepath.Join(repoRoot, "web", "dist")
	}
	webDist = resolvePath(webDist)

	return &Config{
		Host:     envString("HOST", "127.0.0.1"),
		Port:     envInt("PORT", 7071),
		DataDir:  dataDir,
		DBPath:   dbPath,
		WebDist:  webDist,
		BaseURL:  envString("BASE_URL", ""),
		LogLevel: envString("LOG_LEVEL", "info"),

		Scheduler: Scheduler{
			TickMs:      envInt("SCHEDULER_TICK_MS", 30_000),
			Concurrency: envInt("CHECK_CONCURRENCY", 10),
			TimeoutMs:   envInt("CHECK_TIMEOUT_MS", 10_000),
			JitterRatio: 0.1,
		},
		Defaults: Defaults{
			Port:             envInt("DEFAULT_PORT", 443),
			FrequencyMinutes: envInt("DEFAULT_FREQUENCY_MINUTES", 1440),
			Thresholds:       []int{30, 15, 7, 3},
		},
		Security: Security{
			AllowPrivateTargets: envBool("ALLOW_PRIVATE_TARGETS", true),
			CorsOrigins:         splitList(os.Getenv("CORS_ORIGINS")),
		},
		Retention: Retention{
			CertificatesDays:     envInt("RETENTION_CERTIFICATES_DAYS", 180),
			EventsDays:           envInt("RETENTION_EVENTS_DAYS", 90),
			NotificationLogsDays: envInt("RETENTION_NOTIFICATION_LOGS_DAYS", 30),
			CleanupIntervalMs:    envInt("RETENTION_CLEANUP_INTERVAL_MS", 6*3_600_000),
		},
		Notifier: Notifier{
			EmailTimeoutMs: envInt("EMAIL_TIMEOUT_MS", 15_000),
		},
	}
}

func envString(name string, fallback string) string {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	return raw
}

func envInt(name string, fallback int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	return parsed
}

func envBool(name string, fallback bool) bool {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	switch strings.ToLower(raw) {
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

// resolvePath 把相对路径转成基于当前工作目录的绝对路径。
func resolvePath(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

// findRepoRoot 定位仓库根目录。
//
// 依次尝试：REPO_ROOT 环境变量 -> 可执行文件所在目录往上找 -> 当前工作目录往上找。
// 判据是根目录下存在 web/ 目录（server/ 里没有）。
func findRepoRoot() string {
	if explicit := os.Getenv("REPO_ROOT"); explicit != "" {
		return resolvePath(explicit)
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
