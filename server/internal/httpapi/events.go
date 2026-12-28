package httpapi

import (
	"math"
	"net/http"
	"sort"
	"strconv"

	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/lib"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

// itoa 整数转字符串。
func itoa(value int) string {
	return strconv.Itoa(value)
}

// sortByDaysRemaining 按剩余天数升序排序。
//
// missingAsInfinity 为 true 时缺失的天数排到最后，否则按 0 处理。
func sortByDaysRemaining(monitors []domain.Monitor, missingAsInfinity bool) {
	key := func(monitor domain.Monitor) float64 {
		if monitor.DaysRemaining == nil {
			if missingAsInfinity {
				return math.Inf(1)
			}
			return 0
		}
		return *monitor.DaysRemaining
	}
	sort.SliceStable(monitors, func(i, j int) bool {
		return key(monitors[i]) < key(monitors[j])
	})
}

// handleListEvents 列出事件。
func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	filter := store.EventQuery{Limit: lib.ClampLimit(query.Get("limit"), 100, 500)}

	if raw := query.Get("monitorId"); raw != "" {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil {
			filter.MonitorID = id
		}
	}

	if raw, ok := query["acknowledged"]; ok && len(raw) > 0 {
		switch raw[0] {
		case "true":
			filter.HasAcknowledged = true
			filter.Acknowledged = true
		case "false":
			filter.HasAcknowledged = true
			filter.Acknowledged = false
		}
	}

	items, err := store.ListEvents(s.db, filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取事件失败："+err.Error())
		return
	}
	if items == nil {
		items = []domain.Event{}
	}

	writeJSON(w, http.StatusOK, itemsEnvelope[domain.Event]{Items: items})
}

// handleAcknowledgeEvent 确认一条事件。
func (s *Server) handleAcknowledgeEvent(w http.ResponseWriter, r *http.Request) {
	id, httpErr := pathID(r, "id")
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	ok, err := store.AcknowledgeEvent(s.db, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "确认事件失败："+err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "事件不存在")
		return
	}

	writeJSON(w, http.StatusOK, okResult{OK: true})
}

// dashboardTotals 面板顶部的汇总数字。
type dashboardTotals struct {
	Monitors             int `json:"monitors"`
	Enabled              int `json:"enabled"`
	Healthy              int `json:"healthy"`
	Unchecked            int `json:"unchecked"`
	UnacknowledgedEvents int `json:"unacknowledgedEvents"`
}

// dashboardSummary 面板汇总响应。
type dashboardSummary struct {
	Totals       dashboardTotals  `json:"totals"`
	Counts       map[string]int   `json:"counts"`
	Attention    []domain.Monitor `json:"attention"`
	ExpiringSoon []domain.Monitor `json:"expiringSoon"`
	RecentEvents []domain.Event   `json:"recentEvents"`
}

// handleDashboardSummary 面板汇总数据。
func (s *Server) handleDashboardSummary(w http.ResponseWriter, r *http.Request) {
	monitors, err := store.ListMonitors(s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取监控项失败："+err.Error())
		return
	}

	counts, err := store.CountMonitorsByStatus(s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "统计监控项失败："+err.Error())
		return
	}

	unacknowledged, err := store.CountUnacknowledgedEvents(s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "统计事件失败："+err.Error())
		return
	}

	recentEvents, err := store.ListEvents(s.db, store.EventQuery{Limit: 20})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取事件失败："+err.Error())
		return
	}

	// 需要关注：状态非空且不是正常，按剩余天数升序取前 10 条。
	attention := []domain.Monitor{}
	for _, monitor := range monitors {
		if monitor.CurrentStatus == nil || *monitor.CurrentStatus == domain.StatusHealthy {
			continue
		}
		attention = append(attention, monitor)
	}
	sortByDaysRemaining(attention, true)
	if len(attention) > 10 {
		attention = attention[:10]
	}

	// 即将过期：即将过期 + 已过期，按剩余天数升序。
	expiringSoon := []domain.Monitor{}
	for _, monitor := range monitors {
		if monitor.CurrentStatus == nil {
			continue
		}
		status := *monitor.CurrentStatus
		if status == domain.StatusExpiringSoon || status == domain.StatusExpired {
			expiringSoon = append(expiringSoon, monitor)
		}
	}
	sortByDaysRemaining(expiringSoon, false)

	enabled := 0
	for _, monitor := range monitors {
		if monitor.Enabled == 1 {
			enabled++
		}
	}

	writeJSON(w, http.StatusOK, dashboardSummary{
		Totals: dashboardTotals{
			Monitors:             len(monitors),
			Enabled:              enabled,
			Healthy:              counts["healthy"],
			Unchecked:            counts["unchecked"],
			UnacknowledgedEvents: unacknowledged,
		},
		Counts:       counts,
		Attention:    attention,
		ExpiringSoon: expiringSoon,
		RecentEvents: recentEvents,
	})
}

// handleMetrics Prometheus 抓取端点。
//
// 路径放在根目录而不是 /api 下，是为了让 Prometheus 的 scrape_config 可以直接写 /metrics。
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	content, err := store.RenderMetrics(s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成指标失败："+err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(content))
}
