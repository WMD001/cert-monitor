package main

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/config"

	_ "modernc.org/sqlite"
)

// backupFilePattern 同时用于识别需要清理的旧备份。
var backupFilePattern = regexp.MustCompile(`^cert-monitor-\d{8}-\d{6}\.db$`)

type backupInfo struct {
	Integrity   string
	Tables      int
	Monitors    int
	HasMonitors bool
}

// runBackup 执行数据库一致性快照备份，返回进程退出码。
//
// 数据库运行在 WAL 模式，运行时 .db 里可能还没有最新数据，
// 直接复制文件会丢掉 WAL 中已提交的内容，因此统一走 VACUUM INTO。
func runBackup(args []string) int {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	out := fs.String("out", "", "备份输出路径（默认 <数据目录>/backups/cert-monitor-<YYYYMMDD-HHmmss>.db）")
	dbPath := fs.String("db", "", "被备份的数据库文件（默认取 cert-monitor.yml / MON_* 配置）")
	keep := fs.Int("keep", -1, "保留最近多少份备份（默认取 mon_backup_keep / MON_BACKUP_KEEP，小于 1 表示不清理）")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "backup 不接受额外参数：%v\n", fs.Args())
		return 2
	}

	cfg, err := config.Load("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载配置失败：%v\n", err)
		return 1
	}

	source := *dbPath
	if source == "" {
		source = cfg.DBPath
	}
	if _, err := os.Stat(source); err != nil {
		fmt.Fprintf(os.Stderr, "[备份] 失败：找不到数据库文件：%s（请检查 cert-monitor.yml 或 MON_DB_PATH / MON_DATA_DIR，或先启动一次服务完成初始化）\n", source)
		return 1
	}

	target := *out
	if target == "" {
		stamp := time.Now().Format("20060102-150405")
		target = filepath.Join(filepath.Dir(source), "backups", "cert-monitor-"+stamp+".db")
	}
	if _, err := os.Stat(target); err == nil {
		fmt.Fprintf(os.Stderr, "[备份] 失败：备份目标已存在：%s（VACUUM INTO 不允许覆盖，请换一个路径或先删除旧文件）\n", target)
		return 1
	}

	backupKeep := cfg.BackupKeep
	if *keep >= 0 {
		backupKeep = *keep
	}

	fmt.Printf("[备份] 源数据库：%s\n", source)
	fmt.Printf("[备份] 输出文件：%s\n", target)
	if err := createBackup(source, target); err != nil {
		fmt.Fprintf(os.Stderr, "[备份] 失败：%v\n", err)
		return 1
	}

	info, err := verifyBackup(target)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[备份] 失败：校验备份文件时出错：%v\n", err)
		return 1
	}
	if info.Integrity != "ok" {
		fmt.Fprintf(os.Stderr, "[备份] 失败：备份文件完整性校验未通过：%s\n", info.Integrity)
		return 1
	}

	stat, err := os.Stat(target)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[备份] 失败：读取备份文件信息出错：%v\n", err)
		return 1
	}
	fmt.Printf("[备份] 完成：%s（%.2f MB，表 %d 张，完整性 %s",
		target, float64(stat.Size())/(1024*1024), info.Tables, info.Integrity)
	if info.HasMonitors {
		fmt.Printf("，监控项 %d 条", info.Monitors)
	}
	fmt.Println("）")

	removed, err := pruneBackups(filepath.Dir(target), backupKeep)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[备份] 警告：清理旧备份失败：%v\n", err)
		return 1
	}
	if len(removed) > 0 {
		fmt.Printf("[备份] 已清理 %d 份旧备份（保留最近 %d 份）：%s\n",
			len(removed), backupKeep, strings.Join(removed, "、"))
	} else if backupKeep < 1 {
		fmt.Println("[备份] 无需清理旧备份（保留策略已关闭）")
	} else {
		fmt.Printf("[备份] 无需清理旧备份（保留最近 %d 份）\n", backupKeep)
	}
	return 0
}

// createBackup 以 VACUUM INTO 生成单文件一致性快照。
func createBackup(source, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", source+"?_pragma=busy_timeout(10000)")
	if err != nil {
		return err
	}
	defer db.Close()

	escaped := strings.ReplaceAll(target, "'", "''")
	_, err = db.Exec("VACUUM INTO '" + escaped + "'")
	return err
}

// verifyBackup 打开备份文件做一次完整性校验。
func verifyBackup(target string) (backupInfo, error) {
	db, err := sql.Open("sqlite", target)
	if err != nil {
		return backupInfo{}, err
	}
	defer db.Close()

	var info backupInfo
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&info.Integrity); err != nil {
		return backupInfo{}, err
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'").Scan(&info.Tables); err != nil {
		return backupInfo{}, err
	}
	var monitors int
	if err := db.QueryRow("SELECT COUNT(*) FROM monitors").Scan(&monitors); err == nil {
		info.Monitors = monitors
		info.HasMonitors = true
	}
	return info, nil
}

// pruneBackups 只保留最近 keep 份备份，返回被删除的文件名。
func pruneBackups(dir string, keep int) ([]string, error) {
	if keep < 1 {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && backupFilePattern.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names) // 文件名自带时间戳，字典序即时间序
	count := len(names) - keep
	if count < 0 {
		count = 0
	}
	removed := make([]string, 0, count)
	for _, name := range names[:count] {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			return removed, err
		}
		removed = append(removed, name)
	}
	return removed, nil
}
