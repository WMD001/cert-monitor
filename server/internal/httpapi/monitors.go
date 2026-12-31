package httpapi

import (
	"net/http"
	"strings"

	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/lib"
	"github.com/WMD001/cert-monitor/server/internal/logging"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

// itemsEnvelope 列表响应信封。
//
// 空列表输出成 [] 而不是 null，前端可以直接遍历。
type itemsEnvelope[T any] struct {
	Items []T `json:"items"`
}

// monitorDetail 监控项详情响应。
type monitorDetail struct {
	Monitor      domain.Monitor       `json:"monitor"`
	Certificates []domain.Certificate `json:"certificates"`
}

// monitorEnvelope 单个监控项的响应。
type monitorEnvelope struct {
	Monitor *domain.Monitor `json:"monitor"`
}

// bulkResult 批量导入的响应。
type bulkResult struct {
	Created    []bulkCreated     `json:"created"`
	Skipped    []lib.BulkTarget  `json:"skipped"`
	Invalid    []lib.BulkInvalid `json:"invalid"`
	Duplicates []string          `json:"duplicates"`
	Truncated  bool              `json:"truncated"`
	// CheckJobID 导入后自动触发的后台检测任务，前端可据此轮询进度
	CheckJobID string `json:"checkJobId,omitempty"`
}

// bulkCreated 批量导入时新建的监控项。
type bulkCreated struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	Name string `json:"name"`
	ID   int64  `json:"id"`
}

// assertTargetAllowed 内网地址拦截。
//
// host 字段本身也要检查：只看 resolve_ip 的话，
// 直接填 host=192.168.1.1 就能绕过，这个开关近乎无效。
func (s *Server) assertTargetAllowed(host string, resolveIP *string) *httpError {
	if s.cfg.Security.AllowPrivateTargets {
		return nil
	}
	if lib.IsPrivateAddress(host) || (resolveIP != nil && lib.IsPrivateAddress(*resolveIP)) {
		return newHTTPError(http.StatusBadRequest, "当前配置禁止监控内网地址")
	}
	return nil
}

// validateManualExpiryRule 校验检测方式与手动到期时间的搭配关系。
func validateManualExpiryRule(checkType domain.CheckType, manualExpiresAt *string) *httpError {
	if checkType == domain.CheckManual && manualExpiresAt == nil {
		return newHTTPError(http.StatusBadRequest, "手动到期监控必须填写到期时间（manual_expires_at）")
	}
	if checkType != domain.CheckManual && manualExpiresAt != nil {
		return newHTTPError(http.StatusBadRequest, "仅手动到期监控可设置到期时间（manual_expires_at）")
	}
	return nil
}

// handleListMonitors 列出全部监控项。
func (s *Server) handleListMonitors(w http.ResponseWriter, r *http.Request) {
	monitors, err := store.ListMonitors(s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取监控项失败："+err.Error())
		return
	}
	if monitors == nil {
		monitors = []domain.Monitor{}
	}
	writeJSON(w, http.StatusOK, itemsEnvelope[domain.Monitor]{Items: monitors})
}

// handleGetMonitor 取单个监控项及其证书采集历史。
func (s *Server) handleGetMonitor(w http.ResponseWriter, r *http.Request) {
	id, httpErr := pathID(r, "id")
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	monitor, err := store.GetMonitor(s.db, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取监控项失败："+err.Error())
		return
	}
	if monitor == nil {
		writeError(w, http.StatusNotFound, "监控项不存在")
		return
	}

	certificates, err := store.ListCertificates(s.db, monitor.ID, 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取证书记录失败："+err.Error())
		return
	}
	if certificates == nil {
		certificates = []domain.Certificate{}
	}

	writeJSON(w, http.StatusOK, monitorDetail{Monitor: *monitor, Certificates: certificates})
}

// handleCreateMonitor 新建监控项。
func (s *Server) handleCreateMonitor(w http.ResponseWriter, r *http.Request) {
	body, httpErr := decodeBody(r)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	parsed, httpErr := s.parseMonitorBody(body)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	if httpErr := validateManualExpiryRule(parsed.CheckType, parsed.ManualExpiresAt); httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	// 手动到期项不发起网络连接，无需过内网地址限制。
	if parsed.CheckType != domain.CheckManual {
		if httpErr := s.assertTargetAllowed(parsed.Host, parsed.ResolveIP); httpErr != nil {
			writeErrorResponse(w, httpErr)
			return
		}
	}

	enabled := 0
	if parsed.Enabled {
		enabled = 1
	}

	now := store.NowISO()
	monitorID, err := store.InsertMonitor(s.db, store.MonitorInput{
		Name:             parsed.Name,
		Host:             parsed.Host,
		Port:             parsed.Port,
		SNI:              parsed.SNI,
		ResolveIP:        parsed.ResolveIP,
		CheckType:        string(parsed.CheckType),
		FrequencyMinutes: parsed.FrequencyMinutes,
		ThresholdDays:    parsed.ThresholdDays,
		Enabled:          enabled,
		// 立即纳入调度队列
		NextCheckAt:     &now,
		ManualExpiresAt: parsed.ManualExpiresAt,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "创建监控项失败："+err.Error())
		return
	}

	monitor, err := store.GetMonitor(s.db, monitorID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取监控项失败："+err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, monitorEnvelope{Monitor: monitor})
}

// handleUpdateMonitor 局部更新监控项。
func (s *Server) handleUpdateMonitor(w http.ResponseWriter, r *http.Request) {
	id, httpErr := pathID(r, "id")
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	existing, err := store.GetMonitor(s.db, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取监控项失败："+err.Error())
		return
	}
	if existing == nil {
		writeError(w, http.StatusNotFound, "监控项不存在")
		return
	}

	body, httpErr := decodeBody(r)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	parsed, httpErr := s.parseMonitorPatch(body)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	checkType := domain.CheckType(existing.CheckType)
	if parsed.CheckType != nil {
		checkType = *parsed.CheckType
	}
	manualExpiresAt := existing.ManualExpiresAt
	if parsed.ManualExpiryPresent {
		manualExpiresAt = parsed.ManualExpiresAt
	}
	if httpErr := validateManualExpiryRule(checkType, manualExpiresAt); httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	// port / frequency_minutes / enabled 在原版里总是有值（zod 的 default 会补上），
	// 所以这三个字段每次 PATCH 都会被写回。
	port := parsed.Port
	frequency := parsed.FrequencyMinutes
	enabled := parsed.Enabled
	checkTypeValue := string(checkType)
	patch := store.MonitorPatch{
		Name:             parsed.Name,
		Host:             parsed.Host,
		CheckType:        &checkTypeValue,
		Port:             &port,
		FrequencyMinutes: &frequency,
		Enabled:          &enabled,
	}
	if parsed.SNIPresent {
		patch.SNI = store.OptionalString{Set: true, Value: parsed.SNI}
	}
	if parsed.ResolveIPPresent {
		patch.ResolveIP = store.OptionalString{Set: true, Value: parsed.ResolveIP}
	}
	if parsed.ThresholdPresent {
		patch.ThresholdDays = store.OptionalInt{Set: true, Value: parsed.ThresholdDays}
	}
	if parsed.ManualExpiryPresent {
		patch.ManualExpiresAt = store.OptionalString{Set: true, Value: parsed.ManualExpiresAt}
	}

	// 手动到期时间或检测方式变化时立即重检。
	// 到期日推迟（或首次切换为手动类型）时清空旧档位，避免过期档位继续触发；
	// 到期日提前时保留旧档位，让更紧急的档位仍能逐级提醒。
	if checkType == domain.CheckManual && (parsed.ManualExpiryPresent || parsed.CheckType != nil) {
		now := store.NowISO()
		patch.NextCheckAt = store.OptionalString{Set: true, Value: &now}
		postponed := existing.ManualExpiresAt == nil ||
			(manualExpiresAt != nil && *manualExpiresAt > *existing.ManualExpiresAt)
		if postponed {
			patch.CurrentTier = store.OptionalInt{Set: true, Value: nil}
		}
	}

	// host / resolve_ip 有变化时重新过一遍内网地址这一关（手动到期项除外）。
	if checkType != domain.CheckManual && (parsed.Host != nil || parsed.ResolveIPPresent) {
		host := existing.Host
		if parsed.Host != nil {
			host = *parsed.Host
		}
		resolveIP := existing.ResolveIP
		if parsed.ResolveIPPresent {
			resolveIP = parsed.ResolveIP
		}
		if httpErr := s.assertTargetAllowed(host, resolveIP); httpErr != nil {
			writeErrorResponse(w, httpErr)
			return
		}
	}

	if err := store.UpdateMonitor(s.db, id, patch); err != nil {
		writeError(w, http.StatusInternalServerError, "更新监控项失败："+err.Error())
		return
	}

	monitor, err := store.GetMonitor(s.db, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取监控项失败："+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, monitorEnvelope{Monitor: monitor})
}

// handleDeleteMonitor 删除监控项。
func (s *Server) handleDeleteMonitor(w http.ResponseWriter, r *http.Request) {
	id, httpErr := pathID(r, "id")
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	removed, err := store.DeleteMonitor(s.db, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "删除监控项失败："+err.Error())
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "监控项不存在")
		return
	}

	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleCheckMonitor 立即执行一次检测。
func (s *Server) handleCheckMonitor(w http.ResponseWriter, r *http.Request) {
	id, httpErr := pathID(r, "id")
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	monitor, err := store.GetMonitor(s.db, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取监控项失败："+err.Error())
		return
	}
	if monitor == nil {
		writeError(w, http.StatusNotFound, "监控项不存在")
		return
	}

	outcome, err := s.service.CheckMonitor(*monitor)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "检测失败："+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"outcome": outcome})
}

// handleListCertificates 证书采集历史。
func (s *Server) handleListCertificates(w http.ResponseWriter, r *http.Request) {
	id, httpErr := pathID(r, "id")
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	limit := lib.ClampLimit(r.URL.Query().Get("limit"), 50, 200)
	items, err := store.ListCertificates(s.db, id, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取证书记录失败："+err.Error())
		return
	}
	if items == nil {
		items = []domain.Certificate{}
	}

	writeJSON(w, http.StatusOK, itemsEnvelope[domain.Certificate]{Items: items})
}

// handleBulkPreview 批量导入预览，不写入任何数据。
func (s *Server) handleBulkPreview(w http.ResponseWriter, r *http.Request) {
	body, httpErr := decodeBody(r)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	parsed, httpErr := s.parseBulkBody(body)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	writeJSON(w, http.StatusOK, lib.ParseBulkInput(parsed.Text, lib.ParseOptions{DefaultPort: parsed.Port}))
}

// handleBulkCreate 批量导入：按行或逗号分隔的域名批量创建监控项，
// 除端口外其余字段统一使用传入的默认值。
func (s *Server) handleBulkCreate(w http.ResponseWriter, r *http.Request) {
	body, httpErr := decodeBody(r)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	parsed, httpErr := s.parseBulkBody(body)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	result := lib.ParseBulkInput(parsed.Text, lib.ParseOptions{DefaultPort: parsed.Port})

	existing, err := store.ListMonitors(s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取监控项失败："+err.Error())
		return
	}

	// 已有目标集合，用于跳过重复项
	existingKeys := map[string]bool{}
	for _, monitor := range existing {
		existingKeys[strings.ToLower(monitor.Host)+":"+itoa(monitor.Port)] = true
	}

	created := []bulkCreated{}
	skipped := []lib.BulkTarget{}

	for _, target := range result.Targets {
		key := target.Host + ":" + itoa(target.Port)
		if parsed.SkipExisting && existingKeys[key] {
			skipped = append(skipped, target)
			continue
		}

		// 批量导入同样要过内网地址这一关
		if !s.cfg.Security.AllowPrivateTargets && lib.IsPrivateAddress(target.Host) {
			result.Invalid = append(result.Invalid, lib.BulkInvalid{
				Input:  target.Host,
				Reason: "当前配置禁止监控内网地址",
			})
			continue
		}

		existingKeys[key] = true

		enabled := 0
		if parsed.Enabled {
			enabled = 1
		}

		now := store.NowISO()
		monitorID, err := store.InsertMonitor(s.db, store.MonitorInput{
			Name:             target.Name,
			Host:             target.Host,
			Port:             target.Port,
			SNI:              nil,
			ResolveIP:        nil,
			CheckType:        string(domain.CheckTLS),
			FrequencyMinutes: parsed.FrequencyMinutes,
			ThresholdDays:    parsed.ThresholdDays,
			Enabled:          enabled,
			NextCheckAt:      &now,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "创建监控项失败："+err.Error())
			return
		}

		created = append(created, bulkCreated{
			Host: target.Host,
			Port: target.Port,
			Name: target.Name,
			ID:   monitorID,
		})
	}

	// 导入完成后立即对这些新目标发起一次后台检测
	checkJobID := ""
	if len(created) > 0 {
		ids := make([]int64, 0, len(created))
		for _, item := range created {
			ids = append(ids, item.ID)
		}
		if job := s.service.StartCheckJob(ids); job != nil {
			checkJobID = job.ID
		}
	}

	logging.Infof("[bulk] 批量导入完成：新增 %d，跳过 %d，无效 %d，重复 %d，检测任务 %s",
		len(created), len(skipped), len(result.Invalid), len(result.Duplicates), checkJobID)

	writeJSON(w, http.StatusCreated, bulkResult{
		Created:    created,
		Skipped:    skipped,
		Invalid:    result.Invalid,
		Duplicates: result.Duplicates,
		Truncated:  result.Truncated,
		CheckJobID: checkJobID,
	})
}

// parseMonitorIDs 解析批量操作的 ids 数组，校验范围并去重（保持输入顺序）。
func parseMonitorIDs(body requestBody) ([]int64, *httpError) {
	v := newValidator()
	raw, exists := body.field("ids")
	if !exists {
		v.invalidType("ids", "array", undefinedValue{})
		return nil, v.failed()
	}
	items, ok := v.checkArray("ids", raw, 1, 500)
	if !ok {
		return nil, v.failed()
	}

	const maxMonitorID = 1 << 53 // JS 安全整数上限，避免 float64 转 int64 溢出
	seen := make(map[int64]bool, len(items))
	ids := make([]int64, 0, len(items))
	for index, item := range items {
		number, valid := v.at("ids").checkNumber(itoa(index), item, 1, maxMonitorID)
		if !valid {
			continue
		}
		id := int64(number)
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if err := v.failed(); err != nil {
		return nil, err
	}
	return ids, nil
}

// handleBulkDeleteMonitors 批量删除监控项，在一个事务里完成。
func (s *Server) handleBulkDeleteMonitors(w http.ResponseWriter, r *http.Request) {
	body, httpErr := decodeBody(r)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}
	ids, httpErr := parseMonitorIDs(body)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	var deleted int64
	err := s.db.InTransaction(func(tx store.Execer) error {
		var txErr error
		deleted, txErr = store.DeleteMonitors(tx, ids)
		return txErr
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "批量删除失败："+err.Error())
		return
	}
	logging.Infof("[bulk] 批量删除监控项：请求 %d 个，实际删除 %d 个", len(ids), deleted)

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": deleted})
}

// handleBulkSetEnabled 批量启用或暂停监控项。
func (s *Server) handleBulkSetEnabled(w http.ResponseWriter, r *http.Request) {
	body, httpErr := decodeBody(r)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}
	ids, httpErr := parseMonitorIDs(body)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}
	v := newValidator()
	rawEnabled, exists := body.field("enabled")
	if !exists {
		v.invalidType("enabled", "boolean", undefinedValue{})
		writeErrorResponse(w, v.failed())
		return
	}
	enabled, ok := v.checkBool("enabled", rawEnabled)
	if !ok {
		writeErrorResponse(w, v.failed())
		return
	}

	flag := 0
	if enabled {
		flag = 1
	}
	var updated int64
	err := s.db.InTransaction(func(tx store.Execer) error {
		var txErr error
		updated, txErr = store.SetMonitorsEnabled(tx, ids, flag, store.NowISO())
		return txErr
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "批量更新失败："+err.Error())
		return
	}
	logging.Infof("[bulk] 批量%s监控项：请求 %d 个，实际更新 %d 个", map[bool]string{true: "启用", false: "暂停"}[enabled], len(ids), updated)

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": updated})
}

// handleBulkCheckMonitors 批量发起检测任务。
//
// 检测是耗时操作（最多 500 个目标，每个受握手超时约束），这里立即返回任务快照，
// 由后台并发池执行，前端通过 GET /api/monitors/bulk/check/{jobId} 轮询进度。
func (s *Server) handleBulkCheckMonitors(w http.ResponseWriter, r *http.Request) {
	body, httpErr := decodeBody(r)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}
	ids, httpErr := parseMonitorIDs(body)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	job := s.service.StartCheckJob(ids)
	if job == nil {
		writeError(w, http.StatusBadRequest, "请选择要检测的监控项")
		return
	}
	logging.Infof("[bulk] 批量检测 %d 个监控项，任务 %s", len(ids), job.ID)
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
}

// handleGetCheckJob 查询批量检测任务进度。
func (s *Server) handleGetCheckJob(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("jobId"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "缺少任务 ID")
		return
	}
	job, ok := s.service.GetCheckJob(id)
	if !ok {
		writeError(w, http.StatusNotFound, "检测任务不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}
