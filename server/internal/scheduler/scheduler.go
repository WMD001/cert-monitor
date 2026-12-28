// Package scheduler 负责按周期扫描到期监控项、执行检测并触发历史数据清理。
package scheduler

import (
	"sync"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/config"
	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/logging"
	"github.com/WMD001/cert-monitor/server/internal/service"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

// Scheduler 定时调度器。
type Scheduler struct {
	db      *store.DB
	cfg     *config.Config
	service *service.Service

	ticker       *time.Ticker
	cleanupTimer *time.Ticker

	mu      sync.Mutex
	running bool
	stop    chan struct{}
	once    sync.Once
}

// New 构造调度器。
func New(db *store.DB, cfg *config.Config, svc *service.Service) *Scheduler {
	return &Scheduler{
		db:      db,
		cfg:     cfg,
		service: svc,
		stop:    make(chan struct{}),
	}
}

// Start 启动调度器，并立即跑一轮。
func (s *Scheduler) Start() {
	s.once.Do(func() {
		s.ticker = time.NewTicker(time.Duration(s.cfg.Scheduler.TickMs) * time.Millisecond)
		go func() {
			for {
				select {
				case <-s.stop:
					return
				case <-s.ticker.C:
					s.Tick()
				}
			}
		}()

		// 启动后立即跑一轮
		s.Tick()
		s.startCleanup()
	})
}

// Stop 停止调度器。
func (s *Scheduler) Stop() {
	select {
	case <-s.stop:
		return
	default:
		close(s.stop)
	}
	if s.ticker != nil {
		s.ticker.Stop()
	}
	if s.cleanupTimer != nil {
		s.cleanupTimer.Stop()
	}
}

// startCleanup 启动历史数据清理：启动时先跑一次，之后按配置间隔周期执行。
func (s *Scheduler) startCleanup() {
	s.runCleanup()

	interval := s.cfg.Retention.CleanupIntervalMs
	if interval <= 0 {
		return
	}
	s.cleanupTimer = time.NewTicker(time.Duration(interval) * time.Millisecond)
	go func() {
		for {
			select {
			case <-s.stop:
				return
			case <-s.cleanupTimer.C:
				s.runCleanup()
			}
		}
	}()
}

// runCleanup 执行一次数据保留清理。
//
// 清理失败不能影响调度：异常在这里吞掉并记录，调度器继续正常工作。
func (s *Scheduler) runCleanup() {
	options := store.RetentionOptions{
		CertificatesDays:     s.cfg.Retention.CertificatesDays,
		EventsDays:           s.cfg.Retention.EventsDays,
		NotificationLogsDays: s.cfg.Retention.NotificationLogsDays,
		CleanupIntervalMs:    s.cfg.Retention.CleanupIntervalMs,
	}
	result, err := store.CleanupOldData(s.db, options)
	if err != nil {
		logging.Warnf("[retention] 清理历史数据失败（不影响调度）：%v", err)
		return
	}
	logging.Infof("[retention] 清理完成：证书 %d 行，事件 %d 行，推送日志 %d 行",
		result.Certificates, result.Events, result.NotificationLogs)
}

// Tick 扫描到期目标并执行检测。
func (s *Scheduler) Tick() []service.CheckOutcome {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	s.running = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	due, err := store.FindDueMonitors(s.db, s.cfg.Scheduler.Concurrency*3)
	if err != nil {
		logging.Errorf("[scheduler] 查询到期监控项失败：%v", err)
		return nil
	}
	if len(due) == 0 {
		return nil
	}

	return s.runPool(due, s.cfg.Scheduler.Concurrency, s.checkOne)
}

// runPool 简单的并发池：控制同时进行的 TLS 握手数量。
func (s *Scheduler) runPool(items []domain.Monitor, concurrency int, worker func(domain.Monitor) service.CheckOutcome) []service.CheckOutcome {
	results := make([]service.CheckOutcome, len(items))
	limit := concurrency
	if limit > len(items) {
		limit = len(items)
	}
	if limit < 1 {
		return results
	}

	queue := make(chan int)
	var wg sync.WaitGroup

	for i := 0; i < limit; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range queue {
				results[index] = worker(items[index])
			}
		}()
	}

	for index := range items {
		queue <- index
	}
	close(queue)
	wg.Wait()

	return results
}

// checkOne 检测单个目标，失败不影响整体调度。
func (s *Scheduler) checkOne(monitor domain.Monitor) service.CheckOutcome {
	outcome, err := s.service.CheckMonitor(monitor)
	if err != nil {
		logging.Errorf("[scheduler] 检测 %s 失败：%v", monitor.Name, err)
		return service.CheckOutcome{
			MonitorID: monitor.ID,
			Status:    domain.StatusUnreachable,
			Severity:  domain.SeverityCritical,
			Issues:    []string{err.Error()},
			Error:     stringPointer(err.Error()),
		}
	}
	return outcome
}

func stringPointer(value string) *string {
	return &value
}
