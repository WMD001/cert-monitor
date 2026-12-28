package httpapi

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/lib"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

// 这一组函数负责「请求体长什么样」的校验，
// 规则与 TypeScript 版的 zod schema 一一对应。
//
// 注意：这里只校验字段本身，不做业务判断（例如 Webhook 的地址必须是 http/https
// 是发送时才会检查的事，创建渠道时允许先存着）——与原版行为保持一致。

// monitorBodyResult 新建监控项的入参。
type monitorBodyResult struct {
	Name             string
	Host             string
	Port             int
	SNI              *string
	ResolveIP        *string
	CheckType        domain.CheckType
	ManualExpiresAt  *string
	FrequencyMinutes int
	ThresholdDays    *int
	Enabled          bool
}

// parseMonitorBody 校验新建监控项的请求体。
func (s *Server) parseMonitorBody(body requestBody) (monitorBodyResult, *httpError) {
	v := newValidator()
	result := monitorBodyResult{
		Port:             s.cfg.Defaults.Port,
		FrequencyMinutes: s.cfg.Defaults.FrequencyMinutes,
		CheckType:        domain.CheckTLS,
		Enabled:          true,
	}

	result.Name = v.requiredString(body, "name", 1, 120)
	result.Host = v.requiredString(body, "host", 1, 255)

	if value, present, valid := v.optionalInt(body, "port", 1, 65_535); present && valid {
		result.Port = *value
	}
	if value, present, valid := v.optionalString(body, "sni", 1, 255); present && valid {
		result.SNI = value
	}
	if value, present, valid := v.optionalString(body, "resolve_ip", 1, 255); present && valid {
		result.ResolveIP = value
	}
	if value, present, valid := v.optionalInt(body, "frequency_minutes", 5, 43_200); present && valid {
		result.FrequencyMinutes = *value
	}
	if value, present, valid := v.nullableInt(body, "threshold_days", 1, 365); present && valid {
		result.ThresholdDays = value
	}
	if rawType, present := body.field("check_type"); present {
		if text, valid := v.checkEnum("check_type", rawType,
			string(domain.CheckTLS), string(domain.CheckManual)); valid {
			result.CheckType = domain.CheckType(text)
		}
	}
	result.ManualExpiresAt = parseManualExpiryField(v, body)
	if value, present, valid := v.optionalBool(body, "enabled"); present && valid {
		result.Enabled = *value
	}

	if err := v.failed(); err != nil {
		return result, err
	}
	return result, nil
}

// parseManualExpiryField 读取并规范化 manual_expires_at。
//
// 接受 YYYY-MM-DD 或 ISO 8601，统一归一成当天 UTC 零点的 ISOLayout，
// 便于与 current_expires_at 共用存储格式与日期比较逻辑。
func parseManualExpiryField(v *validator, body requestBody) *string {
	value, present, valid := v.optionalString(body, "manual_expires_at", 0, 64)
	if !present || !valid {
		return nil
	}
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil
	}
	normalized, ok := normalizeManualExpiry(*value)
	if !ok {
		v.add(v.path("manual_expires_at"), "请使用 YYYY-MM-DD 或 ISO 8601 格式的到期时间")
		return nil
	}
	return &normalized
}

// normalizeManualExpiry 把日期字符串归一成 UTC 当天零点的 ISOLayout。
func normalizeManualExpiry(raw string) (string, bool) {
	text := strings.TrimSpace(raw)
	if date, err := time.Parse("2006-01-02", text); err == nil {
		return time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC).Format(store.ISOLayout), true
	}
	if parsed, err := lib.ParseISO(text); err == nil {
		utc := parsed.UTC()
		return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC).Format(store.ISOLayout), true
	}
	return "", false
}

// monitorPatchResult 局部更新监控项的入参。
//
// 每个字段用三态表达：没传 / 传了值 / 显式置空。
//
// port / frequency_minutes / enabled 三个字段是「一定有值」的：
// 原版用的是 zod 的 schema.partial()，而 zod v4 的 partial() 会保留字段上的
// .default()，所以这三个字段在请求里没传时也会取到默认值并被写回。
// 这里照抄这个行为，避免同一个接口在两版后端上表现不一致。
type monitorPatchResult struct {
	Name                *string
	Host                *string
	Port                int
	SNI                 *string
	SNIPresent          bool
	ResolveIP           *string
	ResolveIPPresent    bool
	FrequencyMinutes    int
	ThresholdDays       *int
	ThresholdPresent    bool
	CheckType           *domain.CheckType
	ManualExpiresAt     *string
	ManualExpiryPresent bool
	Enabled             int
}

// parseMonitorPatch 校验局部更新监控项的请求体。
func (s *Server) parseMonitorPatch(body requestBody) (monitorPatchResult, *httpError) {
	v := newValidator()
	result := monitorPatchResult{
		Port:             s.cfg.Defaults.Port,
		FrequencyMinutes: s.cfg.Defaults.FrequencyMinutes,
		Enabled:          1,
	}

	if value, present, valid := v.plainString(body, "name", 1, 120); present && valid {
		result.Name = value
	}
	if value, present, valid := v.plainString(body, "host", 1, 255); present && valid {
		result.Host = value
	}
	if value, present, valid := v.optionalInt(body, "port", 1, 65_535); present && valid {
		result.Port = *value
	}
	if value, present, valid := v.optionalString(body, "sni", 1, 255); present && valid {
		result.SNI = value
		result.SNIPresent = present
	}
	if value, present, valid := v.optionalString(body, "resolve_ip", 1, 255); present && valid {
		result.ResolveIP = value
		result.ResolveIPPresent = present
	}
	if value, present, valid := v.optionalInt(body, "frequency_minutes", 5, 43_200); present && valid {
		result.FrequencyMinutes = *value
	}
	if value, present, valid := v.nullableInt(body, "threshold_days", 1, 365); present && valid {
		result.ThresholdDays = value
		result.ThresholdPresent = present
	}
	if rawType, present := body.field("check_type"); present {
		if text, valid := v.checkEnum("check_type", rawType,
			string(domain.CheckTLS), string(domain.CheckManual)); valid {
			checkType := domain.CheckType(text)
			result.CheckType = &checkType
		}
	}
	if _, present := body.field("manual_expires_at"); present {
		result.ManualExpiryPresent = true
		result.ManualExpiresAt = parseManualExpiryField(v, body)
	}
	if value, present, valid := v.optionalBool(body, "enabled"); present && valid {
		result.Enabled = 0
		if *value {
			result.Enabled = 1
		}
	}

	if err := v.failed(); err != nil {
		return result, err
	}
	return result, nil
}

// bulkBodyResult 批量导入的入参。
type bulkBodyResult struct {
	Text             string
	Port             int
	FrequencyMinutes int
	ThresholdDays    *int
	Enabled          bool
	SkipExisting     bool
}

// parseBulkBody 校验批量导入的请求体。
func (s *Server) parseBulkBody(body requestBody) (bulkBodyResult, *httpError) {
	v := newValidator()
	result := bulkBodyResult{
		Port:             s.cfg.Defaults.Port,
		FrequencyMinutes: s.cfg.Defaults.FrequencyMinutes,
		Enabled:          true,
		SkipExisting:     true,
	}

	result.Text = v.requiredString(body, "text", 0, 500_000)

	if value, present, valid := v.optionalInt(body, "port", 1, 65_535); present && valid {
		result.Port = *value
	}
	if value, present, valid := v.optionalInt(body, "frequency_minutes", 5, 43_200); present && valid {
		result.FrequencyMinutes = *value
	}
	if value, present, valid := v.nullableInt(body, "threshold_days", 1, 365); present && valid {
		result.ThresholdDays = value
	}
	if value, present, valid := v.optionalBool(body, "enabled"); present && valid {
		result.Enabled = *value
	}
	if value, present, valid := v.optionalBool(body, "skip_existing"); present && valid {
		result.SkipExisting = *value
	}

	if err := v.failed(); err != nil {
		return result, err
	}
	return result, nil
}

// channelBodyResult 新建通知渠道的入参。
type channelBodyResult struct {
	Name        string
	Type        domain.ChannelType
	Config      *jsonObject
	Enabled     bool
	MinSeverity domain.Severity
}

// parseChannelBody 校验新建通知渠道的请求体。
func (s *Server) parseChannelBody(body requestBody) (channelBodyResult, *httpError) {
	v := newValidator()
	result := channelBodyResult{
		Enabled:     true,
		MinSeverity: domain.SeverityInfo,
	}

	result.Name = v.requiredString(body, "name", 1, 120)

	rawType, present := body.field("type")
	if !present {
		v.invalidOption("type", string(domain.ChannelEmail), string(domain.ChannelWebhook), string(domain.ChannelWeCom))
	} else if text, valid := v.checkEnum("type", rawType,
		string(domain.ChannelEmail), string(domain.ChannelWebhook), string(domain.ChannelWeCom)); valid {
		result.Type = domain.ChannelType(text)
	}

	config, configPresent, configValid := v.optionalRecord(body, "config")
	if configPresent && configValid {
		result.Config = orderedConfig(body, "config", config)
	} else if !configPresent {
		v.invalidType("config", "record", undefinedValue{})
	}

	if value, present, valid := v.optionalBool(body, "enabled"); present && valid {
		result.Enabled = *value
	}
	if value, present, valid := v.optionalString(body, "min_severity", 1, 32); present && valid {
		if text, valid := v.checkEnum("min_severity", *value,
			string(domain.SeverityInfo), string(domain.SeverityWarning), string(domain.SeverityCritical)); valid {
			result.MinSeverity = domain.Severity(text)
		}
	}

	if err := v.failed(); err != nil {
		return result, err
	}
	return result, nil
}

// orderedConfig 取出保持键顺序的配置对象。
//
// 取不到有序版本时退回普通 map（键按字典序），保证功能不受影响。
func orderedConfig(body requestBody, key string, fallback map[string]any) *jsonObject {
	if object, ok := body.orderedField(key); ok {
		return object
	}
	return objectFromMap(fallback)
}

// channelPatchResult 局部更新通知渠道的入参。
//
// enabled / min_severity 是「一定有值」的：原版用 zod 的 schema.partial()，
// 而 zod v4 的 partial() 会保留字段上的 .default()，所以这两个字段在请求里
// 没传时也会取到默认值（enabled=true、min_severity='info'）并被写回。
type channelPatchResult struct {
	Name          *string
	Type          *domain.ChannelType
	Config        *jsonObject
	ConfigPresent bool
	Enabled       int
	MinSeverity   domain.Severity
}

// parseChannelPatch 校验局部更新通知渠道的请求体。
func (s *Server) parseChannelPatch(body requestBody) (channelPatchResult, *httpError) {
	v := newValidator()
	result := channelPatchResult{
		Enabled:     1,
		MinSeverity: domain.SeverityInfo,
	}

	if value, present, valid := v.plainString(body, "name", 1, 120); present && valid {
		result.Name = value
	}
	if rawType, present := body.field("type"); present {
		if text, valid := v.checkEnum("type", rawType,
			string(domain.ChannelEmail), string(domain.ChannelWebhook), string(domain.ChannelWeCom)); valid {
			channelType := domain.ChannelType(text)
			result.Type = &channelType
		}
	}
	if config, present, valid := v.optionalRecord(body, "config"); present {
		result.Config = orderedConfig(body, "config", config)
		result.ConfigPresent = valid
	}
	if value, present, valid := v.optionalBool(body, "enabled"); present && valid {
		result.Enabled = 0
		if *value {
			result.Enabled = 1
		}
	}
	if value, present, valid := v.optionalString(body, "min_severity", 1, 32); present && valid {
		if text, valid := v.checkEnum("min_severity", *value,
			string(domain.SeverityInfo), string(domain.SeverityWarning), string(domain.SeverityCritical)); valid {
			result.MinSeverity = domain.Severity(text)
		}
	}

	if err := v.failed(); err != nil {
		return result, err
	}
	return result, nil
}

// channelTestBodyResult 测试未保存渠道的入参。
type channelTestBodyResult struct {
	Type   domain.ChannelType
	Config *jsonObject
}

// parseChannelTestBody 校验测试未保存渠道的请求体。
func (s *Server) parseChannelTestBody(body requestBody) (channelTestBodyResult, *httpError) {
	v := newValidator()
	result := channelTestBodyResult{}

	rawType, present := body.field("type")
	if !present {
		v.invalidOption("type", string(domain.ChannelEmail), string(domain.ChannelWebhook), string(domain.ChannelWeCom))
	} else if text, valid := v.checkEnum("type", rawType,
		string(domain.ChannelEmail), string(domain.ChannelWebhook), string(domain.ChannelWeCom)); valid {
		result.Type = domain.ChannelType(text)
	}

	config, configPresent, configValid := v.optionalRecord(body, "config")
	if configPresent && configValid {
		result.Config = orderedConfig(body, "config", config)
	} else if !configPresent {
		v.invalidType("config", "record", undefinedValue{})
	}

	if err := v.failed(); err != nil {
		return result, err
	}
	return result, nil
}

// importChannelItem 导入文件里的一条渠道。
type importChannelItem struct {
	Name        string
	Type        domain.ChannelType
	Config      *jsonObject
	Enabled     bool
	MinSeverity domain.Severity
}

// channelImportBodyResult 导入渠道的入参。
type channelImportBodyResult struct {
	Channels []importChannelItem
	Mode     string
}

// parseChannelImportBody 校验导入渠道的请求体。
func (s *Server) parseChannelImportBody(body requestBody) (channelImportBodyResult, *httpError) {
	v := newValidator()
	result := channelImportBodyResult{Mode: "merge"}

	rawChannels, present := body.field("channels")
	if !present {
		v.invalidType("channels", "array", undefinedValue{})
	} else if items, valid := v.checkArray("channels", rawChannels, 1, 200); valid {
		// 取 channels 数组的原始文本，用来还原每条里 config 的键序
		var channelsRaw json.RawMessage
		if fields, err := splitTopLevelObject(body.bytes); err == nil {
			channelsRaw = fields["channels"]
		}

		for index, rawItem := range items {
			object, ok := rawItem.(map[string]any)
			if !ok {
				v.invalidType("channels."+itoa(index), "object", rawItem)
				continue
			}

			item := importChannelItem{
				Enabled:     true,
				MinSeverity: domain.SeverityInfo,
			}
			itemBody := requestBody{raw: object}
			if len(channelsRaw) > 0 {
				if element, found := rawArrayElement(channelsRaw, index); found {
					itemBody.bytes = element
				}
			}
			// 嵌套层级：错误路径形如 channels.0.name
			itemValidator := v.at("channels." + itoa(index))

			item.Name = itemValidator.requiredString(itemBody, "name", 1, 120)

			rawType, typePresent := itemBody.field("type")
			if !typePresent {
				itemValidator.invalidOption("type",
					string(domain.ChannelEmail), string(domain.ChannelWebhook), string(domain.ChannelWeCom))
			} else if text, valid := itemValidator.checkEnum("type", rawType,
				string(domain.ChannelEmail), string(domain.ChannelWebhook), string(domain.ChannelWeCom)); valid {
				item.Type = domain.ChannelType(text)
			}

			config, configPresent, configValid := itemValidator.optionalRecord(itemBody, "config")
			if configPresent && configValid {
				item.Config = orderedConfig(itemBody, "config", config)
			} else if !configPresent {
				itemValidator.invalidType("config", "record", undefinedValue{})
			}

			if value, present, valid := itemValidator.optionalBool(itemBody, "enabled"); present && valid {
				item.Enabled = *value
			}
			if value, present, valid := itemValidator.optionalString(itemBody, "min_severity", 1, 32); present && valid {
				if text, valid := itemValidator.checkEnum("min_severity", *value,
					string(domain.SeverityInfo), string(domain.SeverityWarning), string(domain.SeverityCritical)); valid {
					item.MinSeverity = domain.Severity(text)
				}
			}

			result.Channels = append(result.Channels, item)
		}
	}

	if rawMode, present := body.field("mode"); present {
		if text, valid := v.checkEnum("mode", rawMode, "merge", "replace"); valid {
			result.Mode = text
		}
	}

	if err := v.failed(); err != nil {
		return result, err
	}
	return result, nil
}

// validateChannelConfig 按渠道类型校验各自的配置字段。
//
// 字段路径相对于 config 本身（不带 "config." 前缀），与原版一致。
func validateChannelConfig(channelType domain.ChannelType, config map[string]any) *httpError {
	v := newValidator()

	switch channelType {
	case domain.ChannelEmail:
		v.requiredString(requestBody{raw: config}, "host", 1, 0)
		if raw, present := config["port"]; present {
			v.checkNumber("port", raw, 1, 65_535)
		}
		if raw, present := config["secure"]; present {
			v.checkBool("secure", raw)
		}
		if raw, present := config["user"]; present {
			v.checkString("user", raw, 0, 0)
		}
		if raw, present := config["pass"]; present {
			v.checkString("pass", raw, 0, 0)
		}
		v.requiredString(requestBody{raw: config}, "from", 1, 0)
		if raw, present := config["to"]; present {
			items, valid := v.checkArray("to", raw, 1, 0)
			if valid {
				for index, item := range items {
					v.checkString("to."+itoa(index), item, 3, 0)
				}
			}
		} else {
			v.invalidType("to", "array", undefinedValue{})
		}

	case domain.ChannelWeCom:
		v.requiredString(requestBody{raw: config}, "key", 1, 0)
		if raw, present := config["url"]; present {
			v.checkString("url", raw, 1, 0)
		}
		if raw, present := config["msgtype"]; present {
			v.checkEnum("msgtype", raw, "text", "markdown")
		}
		if raw, present := config["template"]; present {
			v.checkString("template", raw, 0, 20_000)
		}

	default:
		v.requiredString(requestBody{raw: config}, "url", 1, 0)
		if raw, present := config["method"]; present {
			v.checkEnum("method", raw, "POST", "PUT")
		}
		if raw, present := config["headers"]; present {
			headers, valid := v.checkRecord("headers", raw)
			if valid {
				for key, value := range headers {
					v.checkString("headers."+key, value, 0, 0)
				}
			}
		}
		if raw, present := config["secret"]; present {
			v.checkString("secret", raw, 0, 0)
		}
	}

	return v.failed()
}
