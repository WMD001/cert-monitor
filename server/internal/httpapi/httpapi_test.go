package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/WMD001/cert-monitor/server/internal/config"
	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/httpapi"
	"github.com/WMD001/cert-monitor/server/internal/service"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

// 本文件做接口契约测试：校验请求方法、路径、状态码与响应 JSON 的关键字段，
// 重点是 wire format 与 TypeScript 版保持一致——
// 字段名 snake_case、enabled 是数字、空数组是 [] 而不是 null、可空字段显式输出 null。

// apiResponse 一次请求的结果。
type apiResponse struct {
	// Status HTTP 状态码
	Status int
	// Body 解析后的 JSON 对象
	Body map[string]any
	// Raw 原始响应正文
	Raw string
	// Header 响应头
	Header http.Header
}

// newTestServer 起一个跑在内存库上的测试服务。
func newTestServer(t *testing.T) (*httptest.Server, *store.DB) {
	t.Helper()

	// 配置只影响路径与开关，这里全部指向临时目录，避免碰到真实数据
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "cert-monitor.db"))
	t.Setenv("WEB_DIST", t.TempDir())
	t.Setenv("ALLOW_PRIVATE_TARGETS", "false")

	cfg := config.Get()

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("打开内存库失败：%v", err)
	}
	if err := store.Migrate(db); err != nil {
		_ = db.Close()
		t.Fatalf("执行迁移失败：%v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	svc := service.New(db, cfg)
	api := httpapi.New(db, cfg, svc)

	server := httptest.NewUnstartedServer(api.Handler())
	// 换掉默认监听器：默认端口由系统随机分配，落在系统动态端口范围里，
	// 有可能和本机其它服务撞车（详见 listenTestPort 的说明）。
	_ = server.Listener.Close()
	server.Listener = listenTestPort(t)
	server.Start()
	t.Cleanup(server.Close)

	return server, db
}

// listenTestPort 在系统动态端口范围之外挑一个空闲端口。
//
// httptest 默认用端口 0 让系统随机分配，而本机的 TCP 动态端口范围是 1024-15000，
// 正好覆盖了各类服务常用的端口（如 3000）。Windows 上后绑定的通配地址套接字
// 还能把已经绑好的端口整个截走，于是测试请求会被别的服务应答，
// 表现为断言拿到一份完全对不上的响应体。
// 这里固定从 20000 起的区间里挑空闲端口，落在动态端口范围之外，避开这个坑。
func listenTestPort(t *testing.T) net.Listener {
	t.Helper()

	// 随机起点：Windows 上端口要等 TIME_WAIT 结束才能复用，
	// 每次都从头扫会让端口一路往上爬，反复跑测试时很快就撞到区间末尾。
	start := 20000 + rand.Intn(9000)
	for offset := 0; offset < 1000; offset++ {
		port := 20000 + (start-20000+offset)%10000
		listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			return listener
		}
	}
	t.Fatalf("找不到可用的测试端口")
	return nil
}

// doJSON 发一个 JSON 请求并解析响应。
func doJSON(t *testing.T, server *httptest.Server, method string, path string, payload any) apiResponse {
	t.Helper()

	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("序列化请求体失败：%v", err)
		}
		body = bytes.NewReader(encoded)
	}

	request, err := http.NewRequest(method, server.URL+path, body)
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("请求 %s %s 失败：%v", method, path, err)
	}
	defer response.Body.Close()

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("读取响应正文失败：%v", err)
	}

	result := apiResponse{Status: response.StatusCode, Raw: string(raw), Header: response.Header}
	if len(bytes.TrimSpace(raw)) > 0 {
		decoded := map[string]any{}
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("解析响应 JSON 失败：%v（正文：%s）", err, raw)
		}
		result.Body = decoded
	}
	return result
}

// doText 发一个请求并只取原始正文。
func doText(t *testing.T, server *httptest.Server, method string, path string) apiResponse {
	t.Helper()

	request, err := http.NewRequest(method, server.URL+path, nil)
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}

	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("请求 %s %s 失败：%v", method, path, err)
	}
	defer response.Body.Close()

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("读取响应正文失败：%v", err)
	}
	return apiResponse{Status: response.StatusCode, Raw: string(raw), Header: response.Header}
}

// TestHealth 健康检查。
func TestHealth(t *testing.T) {
	server, _ := newTestServer(t)

	response := doJSON(t, server, http.MethodGet, "/api/health", nil)
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d", response.Status, http.StatusOK)
	}
	if ok, _ := response.Body["ok"].(bool); !ok {
		t.Errorf("ok = %v, want true", response.Body["ok"])
	}
	if database := response.Body["database"]; database != "ok" {
		t.Errorf("database = %v, want \"ok\"", database)
	}
	if version := response.Body["version"]; version != "0.1.0" {
		t.Errorf("version = %v, want \"0.1.0\"", version)
	}
}

// TestListMonitorsEmpty 空列表必须是 [] 而不是 null。
func TestListMonitorsEmpty(t *testing.T) {
	server, _ := newTestServer(t)

	response := doJSON(t, server, http.MethodGet, "/api/monitors", nil)
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d", response.Status, http.StatusOK)
	}
	items, ok := response.Body["items"].([]any)
	if !ok {
		t.Fatalf("items = %v, want 数组", response.Body["items"])
	}
	if len(items) != 0 {
		t.Errorf("items 长度 = %d, want 0", len(items))
	}
	if !strings.Contains(response.Raw, `"items":[]`) {
		t.Errorf("空列表应序列化成 []：%s", response.Raw)
	}
}

// TestCreateMonitor 新建监控项。
func TestCreateMonitor(t *testing.T) {
	server, _ := newTestServer(t)

	response := doJSON(t, server, http.MethodPost, "/api/monitors", map[string]any{
		"name": "示例目标",
		"host": "example.com",
	})
	if response.Status != http.StatusCreated {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusCreated, response.Raw)
	}

	monitor, ok := response.Body["monitor"].(map[string]any)
	if !ok {
		t.Fatalf("响应缺少 monitor 对象：%s", response.Raw)
	}
	if monitor["name"] != "示例目标" || monitor["host"] != "example.com" {
		t.Errorf("monitor = %v, 字段与请求不一致", monitor)
	}
	if monitor["port"] != float64(443) {
		t.Errorf("port = %v, want 443", monitor["port"])
	}

	// enabled 必须是数字，不能是布尔
	enabled, ok := monitor["enabled"].(float64)
	if !ok {
		t.Fatalf("enabled = %v（%T）, want 数字", monitor["enabled"], monitor["enabled"])
	}
	if enabled != 1 {
		t.Errorf("enabled = %v, want 1", enabled)
	}

	// 可空字段要显式输出 null，而不是被省略
	for _, field := range []string{"sni", "resolve_ip", "threshold_days", "current_status", "days_remaining"} {
		value, present := monitor[field]
		if !present {
			t.Errorf("字段 %s 被省略了，应显式输出 null", field)
			continue
		}
		if value != nil {
			t.Errorf("字段 %s = %v, want null", field, value)
		}
	}

	// 字段名必须是 snake_case
	for _, field := range []string{"check_type", "frequency_minutes", "current_severity", "current_expires_at", "last_checked_at", "next_check_at", "created_at", "updated_at"} {
		if _, present := monitor[field]; !present {
			t.Errorf("缺少 snake_case 字段 %s", field)
		}
	}
}

// TestCreateMonitorValidation 新建监控项的参数校验。
func TestCreateMonitorValidation(t *testing.T) {
	server, _ := newTestServer(t)

	cases := []struct {
		// name 用例名
		name string
		// payload 请求体
		payload map[string]any
	}{
		{name: "缺少 name", payload: map[string]any{"host": "example.com"}},
		{name: "name 为空串", payload: map[string]any{"name": "", "host": "example.com"}},
		{name: "缺少 host", payload: map[string]any{"name": "示例目标"}},
		{name: "端口为 0", payload: map[string]any{"name": "示例目标", "host": "example.com", "port": 0}},
		{name: "端口越界", payload: map[string]any{"name": "示例目标", "host": "example.com", "port": 70000}},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			response := doJSON(t, server, http.MethodPost, "/api/monitors", test.payload)
			if response.Status != http.StatusBadRequest {
				t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusBadRequest, response.Raw)
			}
			message, ok := response.Body["error"].(string)
			if !ok {
				t.Fatalf("响应缺少 error 字段：%s", response.Raw)
			}
			if message == "" {
				t.Errorf("error 消息为空")
			}
		})
	}
}

// TestGetMonitor 监控项详情。
func TestGetMonitor(t *testing.T) {
	server, _ := newTestServer(t)

	created := doJSON(t, server, http.MethodPost, "/api/monitors", map[string]any{
		"name": "示例目标",
		"host": "example.com",
	})
	if created.Status != http.StatusCreated {
		t.Fatalf("创建监控项失败：%s", created.Raw)
	}
	id := monitorIDOf(t, created.Body)

	response := doJSON(t, server, http.MethodGet, "/api/monitors/"+itoa(id), nil)
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d", response.Status, http.StatusOK)
	}
	monitor, ok := response.Body["monitor"].(map[string]any)
	if !ok {
		t.Fatalf("响应缺少 monitor 对象：%s", response.Raw)
	}
	if monitor["name"] != "示例目标" {
		t.Errorf("monitor.name = %v, want \"示例目标\"", monitor["name"])
	}
	certificates, ok := response.Body["certificates"].([]any)
	if !ok {
		t.Fatalf("响应缺少 certificates 数组：%s", response.Raw)
	}
	if len(certificates) != 0 {
		t.Errorf("certificates 长度 = %d, want 0", len(certificates))
	}

	// 不存在的监控项返回 404
	missing := doJSON(t, server, http.MethodGet, "/api/monitors/999999", nil)
	if missing.Status != http.StatusNotFound {
		t.Errorf("状态码 = %d, want %d", missing.Status, http.StatusNotFound)
	}
}

// TestUpdateMonitor 局部更新：只改名字其余不变，显式传 null 能置空。
func TestUpdateMonitor(t *testing.T) {
	server, _ := newTestServer(t)

	created := doJSON(t, server, http.MethodPost, "/api/monitors", map[string]any{
		"name":           "示例目标",
		"host":           "example.com",
		"port":           8443,
		"sni":            "sni.example.com",
		"threshold_days": 30,
	})
	if created.Status != http.StatusCreated {
		t.Fatalf("创建监控项失败：%s", created.Raw)
	}
	id := monitorIDOf(t, created.Body)

	// 只改名字
	//
	// 注意：原版用的是 zod 的 schema.partial()，而 zod v4 的 partial() 会保留字段上的
	// .default()，因此 port / frequency_minutes / enabled 在请求里没传时也会取到默认值
	// 并被写回（port -> 443、frequency_minutes -> 1440、enabled -> 1）。
	// 这里与原版保持一致，避免同一接口在两版后端上表现不同。
	response := doJSON(t, server, http.MethodPatch, "/api/monitors/"+itoa(id), map[string]any{
		"name": "改名后的目标",
	})
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusOK, response.Raw)
	}
	monitor, ok := response.Body["monitor"].(map[string]any)
	if !ok {
		t.Fatalf("响应缺少 monitor 对象：%s", response.Raw)
	}
	if monitor["name"] != "改名后的目标" {
		t.Errorf("name = %v, want \"改名后的目标\"", monitor["name"])
	}
	if monitor["host"] != "example.com" {
		t.Errorf("host = %v, want \"example.com\"", monitor["host"])
	}
	if monitor["port"] != float64(443) {
		t.Errorf("port = %v, want 443（默认值会被写回）", monitor["port"])
	}
	if monitor["sni"] != "sni.example.com" {
		t.Errorf("sni = %v, want \"sni.example.com\"", monitor["sni"])
	}
	if monitor["threshold_days"] != float64(30) {
		t.Errorf("threshold_days = %v, want 30", monitor["threshold_days"])
	}
	if monitor["enabled"] != float64(1) {
		t.Errorf("enabled = %v, want 1", monitor["enabled"])
	}

	// 显式传 null 置空 sni
	response = doJSON(t, server, http.MethodPatch, "/api/monitors/"+itoa(id), map[string]any{
		"sni": nil,
	})
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusOK, response.Raw)
	}
	monitor, _ = response.Body["monitor"].(map[string]any)
	value, present := monitor["sni"]
	if !present {
		t.Fatalf("sni 字段被省略了，应显式输出 null")
	}
	if value != nil {
		t.Errorf("sni = %v, want null", value)
	}
	// 没传的字段保持原值
	if monitor["threshold_days"] != float64(30) {
		t.Errorf("threshold_days = %v, want 30", monitor["threshold_days"])
	}
	if monitor["host"] != "example.com" {
		t.Errorf("host = %v, want \"example.com\"", monitor["host"])
	}
}

// TestDeleteMonitor 删除监控项，重复删除返回 404。
func TestDeleteMonitor(t *testing.T) {
	server, _ := newTestServer(t)

	created := doJSON(t, server, http.MethodPost, "/api/monitors", map[string]any{
		"name": "示例目标",
		"host": "example.com",
	})
	if created.Status != http.StatusCreated {
		t.Fatalf("创建监控项失败：%s", created.Raw)
	}
	id := monitorIDOf(t, created.Body)

	response := doJSON(t, server, http.MethodDelete, "/api/monitors/"+itoa(id), nil)
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusOK, response.Raw)
	}
	if ok, _ := response.Body["ok"].(bool); !ok {
		t.Errorf("ok = %v, want true", response.Body["ok"])
	}

	again := doJSON(t, server, http.MethodDelete, "/api/monitors/"+itoa(id), nil)
	if again.Status != http.StatusNotFound {
		t.Errorf("重复删除状态码 = %d, want %d", again.Status, http.StatusNotFound)
	}
	if _, ok := again.Body["error"].(string); !ok {
		t.Errorf("404 响应缺少 error 字段：%s", again.Raw)
	}
}

// TestBulkPreview 批量导入预览。
func TestBulkPreview(t *testing.T) {
	server, _ := newTestServer(t)

	response := doJSON(t, server, http.MethodPost, "/api/monitors/bulk/preview", map[string]any{
		"text": "",
	})
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusOK, response.Raw)
	}
	for _, field := range []string{"total", "targets", "duplicates", "invalid", "truncated"} {
		if _, present := response.Body[field]; !present {
			t.Errorf("响应缺少字段 %s：%s", field, response.Raw)
		}
	}
	if response.Body["total"] != float64(0) {
		t.Errorf("total = %v, want 0", response.Body["total"])
	}
	for _, field := range []string{"targets", "duplicates", "invalid"} {
		items, ok := response.Body[field].([]any)
		if !ok {
			t.Fatalf("%s = %v, want 数组", field, response.Body[field])
		}
		if len(items) != 0 {
			t.Errorf("%s 长度 = %d, want 0", field, len(items))
		}
		if !strings.Contains(response.Raw, `"`+field+`":[]`) {
			t.Errorf("%s 应序列化成 []：%s", field, response.Raw)
		}
	}
	if response.Body["truncated"] != false {
		t.Errorf("truncated = %v, want false", response.Body["truncated"])
	}
}

// TestBulkCreate 批量导入监控项。
func TestBulkCreate(t *testing.T) {
	server, _ := newTestServer(t)

	response := doJSON(t, server, http.MethodPost, "/api/monitors/bulk", map[string]any{
		"text": "example.com",
	})
	if response.Status != http.StatusCreated {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusCreated, response.Raw)
	}
	for _, field := range []string{"created", "skipped", "invalid", "duplicates", "truncated"} {
		if _, present := response.Body[field]; !present {
			t.Errorf("响应缺少字段 %s：%s", field, response.Raw)
		}
	}
	created, ok := response.Body["created"].([]any)
	if !ok {
		t.Fatalf("created = %v, want 数组", response.Body["created"])
	}
	if len(created) != 1 {
		t.Fatalf("created 长度 = %d, want 1", len(created))
	}
	target, ok := created[0].(map[string]any)
	if !ok {
		t.Fatalf("created[0] 不是对象：%v", created[0])
	}
	if target["host"] != "example.com" || target["port"] != float64(443) {
		t.Errorf("created[0] = %v, host/port 与输入不一致", target)
	}
	for _, field := range []string{"skipped", "invalid", "duplicates"} {
		items, ok := response.Body[field].([]any)
		if !ok {
			t.Fatalf("%s = %v, want 数组", field, response.Body[field])
		}
		if len(items) != 0 {
			t.Errorf("%s 长度 = %d, want 0", field, len(items))
		}
	}

	// 导入的监控项确实落库了
	list := doJSON(t, server, http.MethodGet, "/api/monitors", nil)
	items, ok := list.Body["items"].([]any)
	if !ok {
		t.Fatalf("items = %v, want 数组", list.Body["items"])
	}
	if len(items) != 1 {
		t.Errorf("监控项数量 = %d, want 1", len(items))
	}
}

// TestListEvents 空事件列表。
func TestListEvents(t *testing.T) {
	server, _ := newTestServer(t)

	response := doJSON(t, server, http.MethodGet, "/api/events", nil)
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d", response.Status, http.StatusOK)
	}
	items, ok := response.Body["items"].([]any)
	if !ok {
		t.Fatalf("items = %v, want 数组", response.Body["items"])
	}
	if len(items) != 0 {
		t.Errorf("items 长度 = %d, want 0", len(items))
	}
	if !strings.Contains(response.Raw, `"items":[]`) {
		t.Errorf("空列表应序列化成 []：%s", response.Raw)
	}
}

// TestAcknowledgeEvent 确认事件。
func TestAcknowledgeEvent(t *testing.T) {
	server, db := newTestServer(t)

	monitorID, err := store.InsertMonitor(db, store.MonitorInput{
		Name:             "示例目标",
		Host:             "example.com",
		Port:             443,
		CheckType:        "tls",
		FrequencyMinutes: 1440,
		Enabled:          1,
	})
	if err != nil {
		t.Fatalf("写入监控项失败：%v", err)
	}
	eventID, err := store.InsertEvent(db, store.EventInput{
		MonitorID: monitorID,
		Type:      domain.EventStatusChanged,
		Severity:  domain.SeverityWarning,
		Title:     "示例事件",
	})
	if err != nil {
		t.Fatalf("写入事件失败：%v", err)
	}

	response := doJSON(t, server, http.MethodPost, "/api/events/"+itoa(eventID)+"/ack", nil)
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusOK, response.Raw)
	}
	if ok, _ := response.Body["ok"].(bool); !ok {
		t.Errorf("ok = %v, want true", response.Body["ok"])
	}

	// 确认之后事件带上确认时间
	event, err := store.GetEvent(db, eventID)
	if err != nil {
		t.Fatalf("读取事件失败：%v", err)
	}
	if event == nil || event.AcknowledgedAt == nil {
		t.Errorf("事件未被标记为已确认：%+v", event)
	}

	// 不存在的事件返回 404
	missing := doJSON(t, server, http.MethodPost, "/api/events/999999/ack", nil)
	if missing.Status != http.StatusNotFound {
		t.Errorf("状态码 = %d, want %d", missing.Status, http.StatusNotFound)
	}
}

// TestListChannels 空渠道列表。
func TestListChannels(t *testing.T) {
	server, _ := newTestServer(t)

	response := doJSON(t, server, http.MethodGet, "/api/channels", nil)
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d", response.Status, http.StatusOK)
	}
	items, ok := response.Body["items"].([]any)
	if !ok {
		t.Fatalf("items = %v, want 数组", response.Body["items"])
	}
	if len(items) != 0 {
		t.Errorf("items 长度 = %d, want 0", len(items))
	}
	if !strings.Contains(response.Raw, `"items":[]`) {
		t.Errorf("空列表应序列化成 []：%s", response.Raw)
	}
}

// TestCreateChannel 新建 Webhook 渠道，敏感字段要脱敏。
func TestCreateChannel(t *testing.T) {
	server, _ := newTestServer(t)

	response := doJSON(t, server, http.MethodPost, "/api/channels", map[string]any{
		"name": "运维机器人",
		"type": "webhook",
		"config": map[string]any{
			"url":    "https://example.com/hook",
			"method": "POST",
			"secret": "REAL_SECRET",
		},
	})
	if response.Status != http.StatusCreated {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusCreated, response.Raw)
	}

	channel, ok := response.Body["channel"].(map[string]any)
	if !ok {
		t.Fatalf("响应缺少 channel 对象：%s", response.Raw)
	}
	if channel["name"] != "运维机器人" || channel["type"] != "webhook" {
		t.Errorf("channel = %v, 字段与请求不一致", channel)
	}

	// config 必须是对象而不是字符串
	config, ok := channel["config"].(map[string]any)
	if !ok {
		t.Fatalf("config = %v（%T）, want 对象", channel["config"], channel["config"])
	}
	if config["url"] != "https://example.com/hook" {
		t.Errorf("config.url = %v, want \"https://example.com/hook\"", config["url"])
	}
	// 敏感字段脱敏成 ***
	if config["secret"] != "***" {
		t.Errorf("config.secret = %v, want \"***\"", config["secret"])
	}
	if channel["enabled"] != float64(1) {
		t.Errorf("enabled = %v, want 1", channel["enabled"])
	}
	if channel["min_severity"] != "info" {
		t.Errorf("min_severity = %v, want \"info\"", channel["min_severity"])
	}
}

// TestExportChannels 导出渠道配置。
func TestExportChannels(t *testing.T) {
	server, db := newTestServer(t)

	if _, err := store.InsertChannel(db, store.ChannelInput{
		Name:        "运维邮箱",
		Type:        domain.ChannelWebhook,
		Config:      `{"url":"https://example.com/hook","secret":"REAL_SECRET"}`,
		Enabled:     1,
		MinSeverity: domain.SeverityWarning,
	}); err != nil {
		t.Fatalf("写入通知渠道失败：%v", err)
	}

	response := doJSON(t, server, http.MethodGet, "/api/channels/export", nil)
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusOK, response.Raw)
	}
	if response.Body["kind"] != "cert-monitor/channels" {
		t.Errorf("kind = %v, want \"cert-monitor/channels\"", response.Body["kind"])
	}
	if response.Body["version"] != float64(1) {
		t.Errorf("version = %v, want 1", response.Body["version"])
	}
	if exportedAt, ok := response.Body["exportedAt"].(string); !ok || exportedAt == "" {
		t.Errorf("exportedAt = %v, want 非空字符串", response.Body["exportedAt"])
	}
	channels, ok := response.Body["channels"].([]any)
	if !ok {
		t.Fatalf("channels = %v, want 数组", response.Body["channels"])
	}
	if len(channels) != 1 {
		t.Fatalf("channels 长度 = %d, want 1", len(channels))
	}
	channel, ok := channels[0].(map[string]any)
	if !ok {
		t.Fatalf("channels[0] 不是对象：%v", channels[0])
	}
	if channel["enabled"] != true {
		t.Errorf("导出文件的 enabled = %v, want true", channel["enabled"])
	}
	// 默认导出剔除敏感字段
	exported, ok := channel["config"].(map[string]any)
	if !ok {
		t.Fatalf("channels[0].config = %v, want 对象", channel["config"])
	}
	if _, present := exported["secret"]; present {
		t.Errorf("导出文件不应包含 secret：%v", exported)
	}
}

// TestImportChannels 导入渠道配置。
func TestImportChannels(t *testing.T) {
	server, _ := newTestServer(t)

	response := doJSON(t, server, http.MethodPost, "/api/channels/import", map[string]any{
		"mode": "merge",
		"channels": []any{
			map[string]any{
				"name":         "运维邮箱",
				"type":         "webhook",
				"config":       map[string]any{"url": "https://example.com/hook"},
				"enabled":      true,
				"min_severity": "info",
			},
		},
	})
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusOK, response.Raw)
	}
	if ok, _ := response.Body["ok"].(bool); !ok {
		t.Errorf("ok = %v, want true", response.Body["ok"])
	}
	if response.Body["created"] != float64(1) {
		t.Errorf("created = %v, want 1", response.Body["created"])
	}
	if response.Body["updated"] != float64(0) {
		t.Errorf("updated = %v, want 0", response.Body["updated"])
	}
	if response.Body["removed"] != float64(0) {
		t.Errorf("removed = %v, want 0", response.Body["removed"])
	}
	if response.Body["total"] != float64(1) {
		t.Errorf("total = %v, want 1", response.Body["total"])
	}

	// 脱敏占位符不允许被导回去
	masked := doJSON(t, server, http.MethodPost, "/api/channels/import", map[string]any{
		"channels": []any{
			map[string]any{
				"name":   "群机器人",
				"type":   "wecom",
				"config": map[string]any{"key": "***"},
			},
		},
	})
	if masked.Status != http.StatusBadRequest {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", masked.Status, http.StatusBadRequest, masked.Raw)
	}
	message, ok := masked.Body["error"].(string)
	if !ok {
		t.Fatalf("响应缺少 error 字段：%s", masked.Raw)
	}
	if !strings.Contains(message, "脱敏占位符") {
		t.Errorf("error = %q, 应说明是脱敏占位符", message)
	}
}

// TestDashboardSummary 面板汇总数据。
func TestDashboardSummary(t *testing.T) {
	server, _ := newTestServer(t)

	response := doJSON(t, server, http.MethodGet, "/api/dashboard/summary", nil)
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusOK, response.Raw)
	}
	for _, field := range []string{"totals", "counts", "attention", "expiringSoon", "recentEvents"} {
		if _, present := response.Body[field]; !present {
			t.Errorf("响应缺少字段 %s：%s", field, response.Raw)
		}
	}

	totals, ok := response.Body["totals"].(map[string]any)
	if !ok {
		t.Fatalf("totals = %v, want 对象", response.Body["totals"])
	}
	for _, field := range []string{"monitors", "enabled", "healthy", "unchecked", "unacknowledgedEvents"} {
		if _, present := totals[field]; !present {
			t.Errorf("totals 缺少字段 %s", field)
		}
	}
	if totals["monitors"] != float64(0) {
		t.Errorf("totals.monitors = %v, want 0", totals["monitors"])
	}

	for _, field := range []string{"attention", "expiringSoon", "recentEvents"} {
		items, ok := response.Body[field].([]any)
		if !ok {
			t.Fatalf("%s = %v, want 数组", field, response.Body[field])
		}
		if len(items) != 0 {
			t.Errorf("%s 长度 = %d, want 0", field, len(items))
		}
	}
}

// TestMetricsEndpoint Prometheus 抓取端点。
func TestMetricsEndpoint(t *testing.T) {
	server, _ := newTestServer(t)

	response := doText(t, server, http.MethodGet, "/metrics")
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d", response.Status, http.StatusOK)
	}
	contentType := response.Header.Get("Content-Type")
	if !strings.Contains(contentType, "text/plain; version=0.0.4") {
		t.Errorf("Content-Type = %q, 应包含 \"text/plain; version=0.0.4\"", contentType)
	}
	if !strings.Contains(response.Raw, "# HELP cert_monitors") {
		t.Errorf("指标正文缺少 # HELP cert_monitors：\n%s", response.Raw)
	}
	if !strings.Contains(response.Raw, "# TYPE cert_monitors gauge") {
		t.Errorf("指标正文缺少 # TYPE cert_monitors gauge：\n%s", response.Raw)
	}
}

// TestUnknownRoute 未知路径返回 404。
func TestUnknownRoute(t *testing.T) {
	server, _ := newTestServer(t)

	response := doJSON(t, server, http.MethodGet, "/api/does-not-exist", nil)
	if response.Status != http.StatusNotFound {
		t.Errorf("状态码 = %d, want %d", response.Status, http.StatusNotFound)
	}
}

// monitorIDOf 从响应里取监控项 ID。
func monitorIDOf(t *testing.T, body map[string]any) int64 {
	t.Helper()

	monitor, ok := body["monitor"].(map[string]any)
	if !ok {
		t.Fatalf("响应缺少 monitor 对象：%v", body)
	}
	id, ok := monitor["id"].(float64)
	if !ok {
		t.Fatalf("monitor.id = %v（%T）, want 数字", monitor["id"], monitor["id"])
	}
	return int64(id)
}

// itoa 整数转字符串。
func itoa(value int64) string {
	return strconv.FormatInt(value, 10)
}
