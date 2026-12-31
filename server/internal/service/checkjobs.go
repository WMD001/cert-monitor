package service

import (
	"fmt"
	"sync"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/logging"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

// CheckJobItem 批量检测任务里单个目标的执行状态。
type CheckJobItem struct {
	MonitorID int64                 `json:"monitorId"`
	Name      string                `json:"name"`
	Host      string                `json:"host"`
	Port      int                   `json:"port"`
	Done      bool                  `json:"done"`
	Status    *domain.MonitorStatus `json:"status"`
	Error     *string               `json:"error"`
}

// CheckJob 批量检测任务快照，前端按 ID 轮询进度。
type CheckJob struct {
	ID         string         `json:"id"`
	Total      int            `json:"total"`
	Done       int            `json:"done"`
	Succeeded  int            `json:"succeeded"`
	Failed     int            `json:"failed"`
	Running    bool           `json:"running"`
	StartedAt  string         `json:"startedAt"`
	FinishedAt *string        `json:"finishedAt"`
	Items      []CheckJobItem `json:"items"`
}

// maxCheckJobs 内存里保留的最近检测任务数，超出后淘汰最早的已结束任务。
const maxCheckJobs = 50

// StartCheckJob 创建并异步执行批量检测任务，立即返回任务快照供调用方轮询。
//
// 检测并发沿用调度器的 mon_check_concurrency，避免批量操作瞬间打满连接数。
// 不存在的监控项会直接以失败项记录，不影响其他目标。
func (s *Service) StartCheckJob(ids []int64) *CheckJob {
	if len(ids) == 0 {
		return nil
	}

	items := make([]CheckJobItem, len(ids))
	monitors := make([]*domain.Monitor, len(ids))
	failedAtStart := 0
	for index, id := range ids {
		items[index] = CheckJobItem{MonitorID: id}
		monitor, err := store.GetMonitor(s.db, id)
		if err != nil {
			message := err.Error()
			items[index].Done = true
			items[index].Error = &message
			failedAtStart++
			continue
		}
		if monitor == nil {
			message := "监控项不存在"
			items[index].Done = true
			items[index].Error = &message
			failedAtStart++
			continue
		}
		monitors[index] = monitor
		items[index].Name = monitor.Name
		items[index].Host = monitor.Host
		items[index].Port = monitor.Port
	}

	now := time.Now()
	s.jobMu.Lock()
	s.jobSeq++
	id := fmt.Sprintf("chk-%d-%d", now.UnixMilli(), s.jobSeq)
	job := &CheckJob{
		ID:        id,
		Total:     len(ids),
		Done:      failedAtStart,
		Failed:    failedAtStart,
		Running:   true,
		StartedAt: now.UTC().Format(store.ISOLayout),
		Items:     items,
	}
	s.jobs[id] = job
	s.jobOrder = append(s.jobOrder, id)
	s.pruneJobsLocked()
	snapshot := cloneCheckJob(job)
	s.jobMu.Unlock()

	logging.Infof("[check] 批量检测任务 %s 开始：共 %d 个目标", id, len(ids))
	go s.runCheckJob(id, monitors, now)
	return snapshot
}

// GetCheckJob 返回指定任务的当前快照。
func (s *Service) GetCheckJob(id string) (*CheckJob, bool) {
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	job, ok := s.jobs[id]
	if !ok {
		return nil, false
	}
	return cloneCheckJob(job), true
}

// runCheckJob 用固定大小的并发池执行批量检测，逐个更新任务进度。
func (s *Service) runCheckJob(id string, monitors []*domain.Monitor, started time.Time) {
	indexes := make([]int, 0, len(monitors))
	for index, monitor := range monitors {
		if monitor != nil {
			indexes = append(indexes, index)
		}
	}

	if len(indexes) > 0 {
		limit := s.cfg.Scheduler.Concurrency
		if limit < 1 {
			limit = 1
		}
		if limit > len(indexes) {
			limit = len(indexes)
		}

		queue := make(chan int)
		var wg sync.WaitGroup
		for worker := 0; worker < limit; worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for index := range queue {
					select {
					case <-s.closedCh:
						// 服务正在关闭，跳过尚未开始的目标
						continue
					default:
					}
					s.checkJobItem(id, index, *monitors[index])
				}
			}()
		}
		for _, index := range indexes {
			queue <- index
		}
		close(queue)
		wg.Wait()
	}

	finished := time.Now()
	s.jobMu.Lock()
	job := s.jobs[id]
	var total, succeeded, failed int
	if job != nil {
		job.Running = false
		finishedAt := finished.UTC().Format(store.ISOLayout)
		job.FinishedAt = &finishedAt
		total, succeeded, failed = job.Total, job.Succeeded, job.Failed
	}
	s.jobMu.Unlock()

	if job != nil {
		logging.Infof("[check] 批量检测任务 %s 完成：共 %d 个，成功 %d，失败 %d，耗时 %s",
			id, total, succeeded, failed, finished.Sub(started).Round(time.Millisecond))
	}
}

// checkJobItem 检测单个目标并回写任务进度。
func (s *Service) checkJobItem(id string, index int, monitor domain.Monitor) {
	outcome, err := s.CheckMonitor(monitor)

	s.jobMu.Lock()
	job := s.jobs[id]
	if job == nil {
		s.jobMu.Unlock()
		return
	}
	item := &job.Items[index]
	item.Done = true
	if err != nil {
		message := err.Error()
		item.Error = &message
		job.Failed++
	} else {
		status := outcome.Status
		item.Status = &status
		job.Succeeded++
	}
	job.Done++
	s.jobMu.Unlock()

	if err != nil {
		logging.Errorf("[check] 批量检测 %s（%s:%d）失败：%v", monitor.Name, monitor.Host, monitor.Port, err)
	}
}

// pruneJobsLocked 清理超出保留数量的旧任务，调用方必须持有 jobMu。
func (s *Service) pruneJobsLocked() {
	for len(s.jobOrder) > maxCheckJobs {
		oldestID := s.jobOrder[0]
		if job, ok := s.jobs[oldestID]; ok && job.Running {
			// 运行中的任务不淘汰，等它结束后的下一轮清理再处理
			return
		}
		delete(s.jobs, oldestID)
		s.jobOrder = s.jobOrder[1:]
	}
}

// cloneCheckJob 返回与内部状态隔离的任务快照。
func cloneCheckJob(job *CheckJob) *CheckJob {
	copied := *job
	copied.Items = make([]CheckJobItem, len(job.Items))
	copy(copied.Items, job.Items)
	return &copied
}
