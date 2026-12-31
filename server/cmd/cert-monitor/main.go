// Command cert-monitor 是证书到期监控服务的启动入口。
//
// 单进程同时提供 HTTP 接口、定时检测与前端静态托管。
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/config"
	"github.com/WMD001/cert-monitor/server/internal/httpapi"
	"github.com/WMD001/cert-monitor/server/internal/logging"
	"github.com/WMD001/cert-monitor/server/internal/scheduler"
	"github.com/WMD001/cert-monitor/server/internal/service"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "backup":
			os.Exit(runBackup(args[1:]))
		case "help", "-h", "--help":
			printUsage()
			return
		default:
			fmt.Fprintf(os.Stderr, "未知命令：%s\n", args[0])
			printUsage()
			os.Exit(2)
		}
	}

	cfg, err := config.Load("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载配置失败：%v\n", err)
		os.Exit(1)
	}
	logging.SetLevel(logging.ParseLevel(cfg.LogLevel))

	// 运行日志文件默认写在数据目录的 logs/ 下，按大小轮转；
	// 初始化失败不影响服务启动，继续只输出到控制台。
	if cfg.LogFile != "" {
		if err := logging.InitFile(cfg.LogFile, int64(cfg.LogMaxSizeMB)*1024*1024, cfg.LogMaxBackups); err != nil {
			logging.Warnf("初始化日志文件失败：%v（仅输出到控制台）", err)
		} else {
			defer logging.CloseFile()
			logging.Infof("运行日志文件：%s（单文件上限 %d MB，保留 %d 份历史）",
				cfg.LogFile, cfg.LogMaxSizeMB, cfg.LogMaxBackups)
		}
	}

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		logging.Fatalf("打开数据库失败：%v", err)
	}
	defer db.Close()

	if err := store.Migrate(db); err != nil {
		logging.Fatalf("数据库迁移失败：%v", err)
	}

	svc := service.New(db, cfg)
	defer svc.Close()
	api := httpapi.New(db, cfg, svc)
	scheduler := scheduler.New(db, cfg, svc)
	scheduler.Start()
	defer scheduler.Stop()

	server := &http.Server{
		Addr:              cfg.Host + ":" + strconv.Itoa(cfg.Port),
		Handler:           api.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	configSource := cfg.ConfigFile
	if configSource == "" {
		configSource = "内置默认值"
	}
	logging.Infof("配置文件：%s", configSource)
	logging.Infof("证书监控服务已启动 http://%s:%d（数据库：%s）", cfg.Host, cfg.Port, cfg.DBPath)
	logging.Infof("数据保留策略：\n%s", store.DescribeRetention(store.RetentionOptions{
		CertificatesDays:     cfg.Retention.CertificatesDays,
		EventsDays:           cfg.Retention.EventsDays,
		NotificationLogsDays: cfg.Retention.NotificationLogsDays,
		CleanupIntervalMs:    cfg.Retention.CleanupIntervalMs,
	}))

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-errCh:
		logging.Fatalf("HTTP 服务启动失败：%v", err)
	case sig := <-signalCh:
		logging.Infof("收到 %s，正在关闭...", sig)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		logging.Errorf("关闭 HTTP 服务时出错：%v", err)
	}
}

func printUsage() {
	fmt.Print(`用法：cert-monitor [命令]

命令：
  （无参数）      启动证书监控服务（HTTP API + 定时检测 + 前端托管）
  backup          生成数据库一致性快照并清理旧备份
  help            显示本帮助

backup 选项：
  --out <路径>    备份输出路径，默认 <数据目录>/backups/cert-monitor-<时间戳>.db
  --keep <份数>   保留最近多少份备份，默认取 mon_backup_keep / MON_BACKUP_KEEP
  --db <路径>     被备份的数据库文件，默认取 cert-monitor.yml / MON_* 配置
`)
}
