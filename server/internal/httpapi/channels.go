package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/notifier"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

// ExportVersion 导出文件里的信封格式版本。
const ExportVersion = 1

// ChannelExportKind 渠道导出信封的类型标识。
const ChannelExportKind = "cert-monitor/channels"

// secretFields 敏感字段：密码、签名密钥、机器人 key。
var secretFields = []string{"pass", "secret", "key"}

// channelView 对外输出的渠道，配置里的敏感字段已脱敏。
type channelView struct {
	ID          int64              `json:"id"`
	Name        string             `json:"name"`
	Type        domain.ChannelType `json:"type"`
	Config      any                `json:"config"`
	Enabled     int                `json:"enabled"`
	MinSeverity domain.Severity    `json:"min_severity"`
	CreatedAt   string             `json:"created_at"`
	UpdatedAt   string             `json:"updated_at"`
}

// channelEnvelope 单个渠道的响应。
type channelEnvelope struct {
	Channel channelView `json:"channel"`
}

// exportChannel 导出文件里的一条渠道。
type exportChannel struct {
	Name        string             `json:"name"`
	Type        domain.ChannelType `json:"type"`
	Config      any                `json:"config"`
	Enabled     bool               `json:"enabled"`
	MinSeverity domain.Severity    `json:"min_severity"`
}

// exportEnvelope 导出文件的信封。
type exportEnvelope struct {
	Kind       string          `json:"kind"`
	Version    int             `json:"version"`
	ExportedAt string          `json:"exportedAt"`
	Channels   []exportChannel `json:"channels"`
}

// importResult 导入渠道的结果。
type importResult struct {
	OK      bool `json:"ok"`
	Created int  `json:"created"`
	Updated int  `json:"updated"`
	Removed int  `json:"removed"`
	Total   int  `json:"total"`
}

// okResult 通用确认响应。
type okResult struct {
	OK bool `json:"ok"`
}

// testResult 测试通知的结果。
type testResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// parseConfig 解析库里存的配置 JSON，坏了就当空对象。
func parseConfig(raw string) map[string]any {
	parsed := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return map[string]any{}
	}
	return parsed
}

// isTruthy 复刻 JS 的真值判断：空串、0、null、false 都算假。
func isTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case float64:
		return typed != 0
	case string:
		return typed != ""
	default:
		return true
	}
}

// sanitizeConfig 把配置里的敏感字段脱敏成 ***。
//
// 值为空时直接把这个字段删掉——脱敏占位符一旦被原样导回去，
// 导入时无法区分它是占位符还是真密钥，只能整个拒绝。
//
// 返回的对象保持原来的键顺序，与原版一致。
func sanitizeConfig(raw string) any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return newJSONObject()
	}

	var probe any
	if err := json.Unmarshal([]byte(trimmed), &probe); err != nil {
		return newJSONObject()
	}
	if probe == nil {
		return probe
	}
	if _, ok := probe.(map[string]any); !ok {
		return probe
	}

	object, err := parseJSONObject([]byte(trimmed))
	if err != nil {
		return newJSONObject()
	}
	for _, field := range secretFields {
		value, ok := object.Get(field)
		if !ok {
			continue
		}
		if isTruthy(value) {
			object.Set(field, "***")
		} else {
			object.Delete(field)
		}
	}
	return object
}

// buildExportConfig 生成导出用的配置。
//
// 默认**剔除**敏感字段（而不是替换成 ***）：
// 脱敏占位符一旦被原样导回去，导入时无法区分它是占位符还是真密钥，
// 只能整个拒绝。直接不写这个字段，导入时按「缺少密钥」报错，语义更清楚。
func buildExportConfig(raw string, includeSecrets bool) any {
	object, err := parseJSONObject([]byte(strings.TrimSpace(raw)))
	if err != nil {
		object = newJSONObject()
	}
	if includeSecrets {
		return object
	}

	safe := object.Clone()
	for _, field := range secretFields {
		safe.Delete(field)
	}
	return safe
}

// mergeChannelConfig 合并新配置与库中原有的配置。
//
// 前端拿到的配置里 pass/secret/key 是脱敏后的 '***'。
// 如果直接整体覆盖，用户只是改个渠道名字，真实密钥就会被永久抹成 '***'，
// 接口照常返回 200，直到真正推送时才失败。
// 所以这里做合并语义：值为 '***' 的敏感字段沿用库中原值。
func mergeChannelConfig(existingRaw string, incoming *jsonObject) *jsonObject {
	existing, err := parseJSONObject([]byte(strings.TrimSpace(existingRaw)))
	if err != nil {
		existing = newJSONObject()
	}

	// 等价于 JS 的 { ...existing, ...incoming }：
	// 已有的键保留原位置并覆盖取值，新键追加到末尾。
	merged := existing.Clone()
	if incoming != nil {
		for _, key := range incoming.Keys() {
			value, _ := incoming.Get(key)
			merged.Set(key, value)
		}
	}

	for _, field := range secretFields {
		value, ok := merged.Get(field)
		if !ok || value != "***" {
			continue
		}
		if original, exists := existing.Get(field); exists {
			merged.Set(field, original)
		}
	}
	return merged
}

// toView 把渠道记录转成对外输出（配置已脱敏）。
func toView(channel domain.Channel) channelView {
	return channelView{
		ID:          channel.ID,
		Name:        channel.Name,
		Type:        channel.Type,
		Config:      sanitizeConfig(channel.Config),
		Enabled:     channel.Enabled,
		MinSeverity: channel.MinSeverity,
		CreatedAt:   channel.CreatedAt,
		UpdatedAt:   channel.UpdatedAt,
	}
}

// handleListChannels 列出全部通知渠道。
func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request) {
	channels, err := store.ListChannels(s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取通知渠道失败："+err.Error())
		return
	}

	items := []channelView{}
	for _, channel := range channels {
		items = append(items, toView(channel))
	}

	writeJSON(w, http.StatusOK, itemsEnvelope[channelView]{Items: items})
}

// handleExportChannels 导出渠道配置。
//
// 默认剔除敏感字段（密码 / 签名密钥 / 机器人 key），适合留档与分享；
// includeSecrets=true 时带上真实密钥，用于换机迁移。
//
// 这个端点没有鉴权（项目定位是内网自用），所以默认不吐密钥——
// 需要密钥时必须显式加参数，且调用方自己负责把导出文件保护好。
func (s *Server) handleExportChannels(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	includeSecrets := query.Get("includeSecrets") == "true" || query.Get("includeSecrets") == "1"

	channels, err := store.ListChannels(s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取通知渠道失败："+err.Error())
		return
	}

	items := []exportChannel{}
	for _, channel := range channels {
		items = append(items, exportChannel{
			Name:        channel.Name,
			Type:        channel.Type,
			Config:      buildExportConfig(channel.Config, includeSecrets),
			Enabled:     channel.Enabled == 1,
			MinSeverity: channel.MinSeverity,
		})
	}

	writeJSON(w, http.StatusOK, exportEnvelope{
		Kind:       ChannelExportKind,
		Version:    ExportVersion,
		ExportedAt: store.NowISO(),
		Channels:   items,
	})
}

// handleImportChannels 导入渠道配置。
//
// 所有条目先全部校验通过再落库，避免导入一半失败留下半截数据。
// mode=merge 时同名覆盖、不同名新增；mode=replace 时先清空再全部写入。
func (s *Server) handleImportChannels(w http.ResponseWriter, r *http.Request) {
	body, httpErr := decodeBody(r)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	parsed, httpErr := s.parseChannelImportBody(body)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	// 每条渠道的配置再单独校验一遍，任一条不合法就整份不写入
	for index, item := range parsed.Channels {
		position := index + 1
		for _, field := range secretFields {
			value, _ := item.Config.Get(field)
			if value == "***" {
				writeError(w, http.StatusBadRequest,
					"第 "+itoa(position)+" 条「"+item.Name+"」的 "+field+" 是脱敏占位符 ***，无法导入；"+
						"请在导出时勾选「包含敏感字段」重新导出")
				return
			}
		}
		if configErr := validateChannelConfig(item.Type, item.Config.Map()); configErr != nil {
			writeError(w, http.StatusBadRequest,
				"第 "+itoa(position)+" 条「"+item.Name+"」配置不合法："+configErr.message)
			return
		}
	}

	existing, err := store.ListChannels(s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取通知渠道失败："+err.Error())
		return
	}

	byName := map[string]domain.Channel{}
	for _, channel := range existing {
		byName[channel.Name] = channel
	}

	created := 0
	updated := 0
	removed := 0

	if parsed.Mode == "replace" {
		for _, channel := range existing {
			ok, err := store.DeleteChannel(s.db, channel.ID)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "导入渠道失败："+err.Error())
				return
			}
			if ok {
				removed++
			}
		}
	}

	for _, item := range parsed.Channels {
		encoded, err := marshalNoEscape(item.Config)
		if err != nil {
			writeError(w, http.StatusBadRequest, "渠道配置不是合法的 JSON")
			return
		}
		encodedText := string(encoded)
		enabled := 0
		if item.Enabled {
			enabled = 1
		}

		var target *domain.Channel
		if parsed.Mode != "replace" {
			if existingChannel, ok := byName[item.Name]; ok {
				target = &existingChannel
			}
		}

		if target != nil {
			if err := store.UpdateChannel(s.db, target.ID, store.ChannelPatch{
				Name:        &item.Name,
				Type:        &item.Type,
				Config:      &encodedText,
				Enabled:     &enabled,
				MinSeverity: &item.MinSeverity,
			}); err != nil {
				writeError(w, http.StatusInternalServerError, "导入渠道失败："+err.Error())
				return
			}
			updated++
			continue
		}

		if _, err := store.InsertChannel(s.db, store.ChannelInput{
			Name:        item.Name,
			Type:        item.Type,
			Config:      encodedText,
			Enabled:     enabled,
			MinSeverity: item.MinSeverity,
		}); err != nil {
			writeError(w, http.StatusInternalServerError, "导入渠道失败："+err.Error())
			return
		}
		created++
	}

	writeJSON(w, http.StatusOK, importResult{
		OK:      true,
		Created: created,
		Updated: updated,
		Removed: removed,
		Total:   len(parsed.Channels),
	})
}

// handleCreateChannel 新建通知渠道。
func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	body, httpErr := decodeBody(r)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	parsed, httpErr := s.parseChannelBody(body)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	if configErr := validateChannelConfig(parsed.Type, parsed.Config.Map()); configErr != nil {
		writeErrorResponse(w, configErr)
		return
	}

	encoded, err := marshalNoEscape(parsed.Config)
	if err != nil {
		writeError(w, http.StatusBadRequest, "渠道配置不是合法的 JSON")
		return
	}

	enabled := 0
	if parsed.Enabled {
		enabled = 1
	}

	channelID, err := store.InsertChannel(s.db, store.ChannelInput{
		Name:        parsed.Name,
		Type:        parsed.Type,
		Config:      string(encoded),
		Enabled:     enabled,
		MinSeverity: parsed.MinSeverity,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "创建通知渠道失败："+err.Error())
		return
	}

	channel, err := store.GetChannel(s.db, channelID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取通知渠道失败："+err.Error())
		return
	}
	if channel == nil {
		writeError(w, http.StatusInternalServerError, "创建通知渠道失败：渠道不存在")
		return
	}

	writeJSON(w, http.StatusCreated, channelEnvelope{Channel: toView(*channel)})
}

// handleUpdateChannel 局部更新通知渠道。
func (s *Server) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	id, httpErr := pathID(r, "id")
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	existing, err := store.GetChannel(s.db, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取通知渠道失败："+err.Error())
		return
	}
	if existing == nil {
		writeError(w, http.StatusNotFound, "通知渠道不存在")
		return
	}

	body, httpErr := decodeBody(r)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	parsed, httpErr := s.parseChannelPatch(body)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	// enabled / min_severity 在原版里总是有值（zod 的 default 会补上），
	// 所以这两个字段每次 PATCH 都会被写回。
	enabled := parsed.Enabled
	minSeverity := parsed.MinSeverity
	patch := store.ChannelPatch{
		Name:        parsed.Name,
		Type:        parsed.Type,
		Enabled:     &enabled,
		MinSeverity: &minSeverity,
	}

	if parsed.ConfigPresent {
		// 配置按合并语义处理：脱敏成 *** 的敏感字段沿用库中原值，
		// 避免「只改个名字」就把真实密钥永久抹掉。
		effective := parsed.Config
		typeChanged := parsed.Type != nil && *parsed.Type != existing.Type
		if !typeChanged {
			effective = mergeChannelConfig(existing.Config, parsed.Config)
		}

		// 校验合并后的最终配置，保证存下去的和校验过的是同一份
		effectiveType := existing.Type
		if parsed.Type != nil {
			effectiveType = *parsed.Type
		}
		if configErr := validateChannelConfig(effectiveType, effective.Map()); configErr != nil {
			writeErrorResponse(w, configErr)
			return
		}

		encoded, err := marshalNoEscape(effective)
		if err != nil {
			writeError(w, http.StatusBadRequest, "渠道配置不是合法的 JSON")
			return
		}
		encodedText := string(encoded)
		patch.Config = &encodedText
	}

	if err := store.UpdateChannel(s.db, id, patch); err != nil {
		writeError(w, http.StatusInternalServerError, "更新通知渠道失败："+err.Error())
		return
	}

	channel, err := store.GetChannel(s.db, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取通知渠道失败："+err.Error())
		return
	}
	if channel == nil {
		writeError(w, http.StatusInternalServerError, "更新通知渠道失败：渠道不存在")
		return
	}

	writeJSON(w, http.StatusOK, channelEnvelope{Channel: toView(*channel)})
}

// handleDeleteChannel 删除通知渠道。
func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	id, httpErr := pathID(r, "id")
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	removed, err := store.DeleteChannel(s.db, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "删除通知渠道失败："+err.Error())
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "通知渠道不存在")
		return
	}

	writeJSON(w, http.StatusOK, okResult{OK: true})
}

// buildTestPayload 测试通知的固定内容。
func buildTestPayload() notifier.Payload {
	return notifier.Payload{
		EventID:        0,
		MonitorID:      0,
		MonitorName:    "测试目标",
		Host:           "example.com",
		Port:           443,
		Title:          "通知渠道测试",
		Message:        "这是一条来自证书监控的测试通知，收到即表示渠道配置正确。",
		Severity:       domain.SeverityInfo,
		Status:         domain.StatusHealthy,
		ExpiresAt:      nil,
		DaysRemaining:  nil,
		Fingerprint256: nil,
		OccurredAt:     store.NowISO(),
	}
}

// sendTestNotification 按渠道类型发送一条测试通知。
func sendTestNotification(channelType domain.ChannelType, config map[string]any, baseURL string) error {
	payload := buildTestPayload()
	switch channelType {
	case domain.ChannelEmail:
		parsed, err := notifier.ParseEmailConfig(config)
		if err != nil {
			return err
		}
		return notifier.SendEmail(parsed, payload, 15_000)
	case domain.ChannelWebhook:
		parsed, err := notifier.ParseWebhookConfig(config)
		if err != nil {
			return err
		}
		return notifier.SendWebhook(parsed, payload, 15_000)
	case domain.ChannelWeCom:
		parsed, err := notifier.ParseWeComConfig(config)
		if err != nil {
			return err
		}
		return notifier.SendWeCom(parsed, payload, baseURL, 10_000)
	default:
		return newHTTPError(http.StatusBadRequest, "未知渠道类型：%s", channelType)
	}
}

// handleTestChannelConfig 测试尚未保存的渠道配置。
//
// 直接使用请求里带来的配置发一条测试通知，不落库、不写通知日志，
// 便于用户在填写密钥的当下就确认配置是否可用。
func (s *Server) handleTestChannelConfig(w http.ResponseWriter, r *http.Request) {
	body, httpErr := decodeBody(r)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	parsed, httpErr := s.parseChannelTestBody(body)
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	if configErr := validateChannelConfig(parsed.Type, parsed.Config.Map()); configErr != nil {
		writeErrorResponse(w, configErr)
		return
	}

	if err := sendTestNotification(parsed.Type, parsed.Config.Map(), s.cfg.BaseURL); err != nil {
		writeError(w, http.StatusBadRequest, "测试发送失败："+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, testResult{OK: true, Message: "测试通知已发送，请检查接收端是否收到"})
}

// handleTestChannel 发送测试通知（已保存的渠道）。
func (s *Server) handleTestChannel(w http.ResponseWriter, r *http.Request) {
	id, httpErr := pathID(r, "id")
	if httpErr != nil {
		writeErrorResponse(w, httpErr)
		return
	}

	channel, err := store.GetChannel(s.db, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取通知渠道失败："+err.Error())
		return
	}
	if channel == nil {
		writeError(w, http.StatusNotFound, "通知渠道不存在")
		return
	}

	config := parseConfig(channel.Config)
	if err := sendTestNotification(channel.Type, config, s.cfg.BaseURL); err != nil {
		detail := err.Error()
		_ = store.InsertNotificationLog(s.db, channel.ID, nil, store.NotificationFailed, &detail)
		writeError(w, http.StatusBadRequest, "测试发送失败："+detail)
		return
	}

	_ = store.InsertNotificationLog(s.db, channel.ID, nil, store.NotificationSent, nil)
	writeJSON(w, http.StatusOK, testResult{OK: true, Message: "测试通知已发送"})
}
