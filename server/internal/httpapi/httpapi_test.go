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
	"time"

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
	t.Setenv("MON_DATA_DIR", t.TempDir())
	t.Setenv("MON_DB_PATH", filepath.Join(t.TempDir(), "cert-monitor.db"))
	t.Setenv("MON_WEB_DIST", t.TempDir())
	t.Setenv("MON_ALLOW_PRIVATE_TARGETS", "false")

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
	t.Cleanup(api.Close)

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
	jobID, ok := response.Body["checkJobId"].(string)
	if !ok || jobID == "" {
		t.Errorf("批量导入后应自动创建检测任务：%s", response.Raw)
	}
}

// TestBulkDeleteMonitors 批量删除监控项，核对去重、不存在的 ID 与参数校验。
func TestBulkDeleteMonitors(t *testing.T) {
	server, _ := newTestServer(t)

	ids := make([]int64, 0, 3)
	for _, host := range []string{"a.example.com", "b.example.com", "c.example.com"} {
		created := doJSON(t, server, http.MethodPost, "/api/monitors", map[string]any{
			"name": host,
			"host": host,
		})
		if created.Status != http.StatusCreated {
			t.Fatalf("创建 %s 失败：%s", host, created.Raw)
		}
		ids = append(ids, monitorIDOf(t, created.Body))
	}

	response := doJSON(t, server, http.MethodPost, "/api/monitors/bulk/delete", map[string]any{
		"ids": []any{ids[0], ids[1], ids[0], 999999},
	})
	if response.Status != http.StatusOK {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusOK, response.Raw)
	}
	if response.Body["ok"] != true || response.Body["deleted"] != float64(2) {
		t.Errorf("响应 = %v, want ok=true deleted=2", response.Body)
	}

	list := doJSON(t, server, http.MethodGet, "/api/monitors", nil)
	items, _ := list.Body["items"].([]any)
	if len(items) != 1 {
		t.Errorf("剩余监控项 = %d, want 1", len(items))
	}

	// 空数组与非法元素都应拒绝
	for _, payload := range []map[string]any{
		{"ids": []any{}},
		{"ids": []any{0}},
		{"ids": []any{"abc"}},
		{},
	} {
		bad := doJSON(t, server, http.MethodPost, "/api/monitors/bulk/delete", payload)
		if bad.Status != http.StatusBadRequest {
			t.Errorf("非法入参 %v 状态码 = %d, want 400", payload, bad.Status)
		}
	}
}

// TestBulkSetEnabled 批量暂停与启用监控项。
func TestBulkSetEnabled(t *testing.T) {
	server, _ := newTestServer(t)

	ids := make([]int64, 0, 2)
	for _, host := range []string{"a.example.com", "b.example.com"} {
		created := doJSON(t, server, http.MethodPost, "/api/monitors", map[string]any{
			"name": host,
			"host": host,
		})
		if created.Status != http.StatusCreated {
			t.Fatalf("创建 %s 失败：%s", host, created.Raw)
		}
		ids = append(ids, monitorIDOf(t, created.Body))
	}

	paused := doJSON(t, server, http.MethodPost, "/api/monitors/bulk/enabled", map[string]any{
		"ids": ids, "enabled": false,
	})
	if paused.Status != http.StatusOK || paused.Body["updated"] != float64(2) {
		t.Fatalf("批量暂停失败：%s", paused.Raw)
	}
	list := doJSON(t, server, http.MethodGet, "/api/monitors", nil)
	for _, raw := range list.Body["items"].([]any) {
		item := raw.(map[string]any)
		if item["enabled"] != float64(0) {
			t.Errorf("暂停后 enabled = %v, want 0", item["enabled"])
		}
	}

	resumed := doJSON(t, server, http.MethodPost, "/api/monitors/bulk/enabled", map[string]any{
		"ids": ids, "enabled": true,
	})
	if resumed.Status != http.StatusOK || resumed.Body["updated"] != float64(2) {
		t.Fatalf("批量启用失败：%s", resumed.Raw)
	}
	list = doJSON(t, server, http.MethodGet, "/api/monitors", nil)
	for _, raw := range list.Body["items"].([]any) {
		item := raw.(map[string]any)
		if item["enabled"] != float64(1) {
			t.Errorf("启用后 enabled = %v, want 1", item["enabled"])
		}
		if item["next_check_at"] == nil {
			t.Errorf("启用后应立即可检测，next_check_at 不应为空")
		}
	}

	bad := doJSON(t, server, http.MethodPost, "/api/monitors/bulk/enabled", map[string]any{
		"ids": ids, "enabled": "yes",
	})
	if bad.Status != http.StatusBadRequest {
		t.Errorf("enabled 非法类型状态码 = %d, want 400", bad.Status)
	}
}

// TestBulkCheckMonitors 批量检测任务：异步执行、轮询进度与参数校验。
func TestBulkCheckMonitors(t *testing.T) {
	server, _ := newTestServer(t)

	ids := make([]int64, 0, 2)
	for _, host := range []string{"asset-a", "asset-b"} {
		created := doJSON(t, server, http.MethodPost, "/api/monitors", map[string]any{
			"name":              host,
			"host":              host,
			"check_type":        "manual",
			"manual_expires_at": "2027-03-01",
		})
		if created.Status != http.StatusCreated {
			t.Fatalf("创建 %s 失败：%s", host, created.Raw)
		}
		ids = append(ids, monitorIDOf(t, created.Body))
	}

	started := doJSON(t, server, http.MethodPost, "/api/monitors/bulk/check", map[string]any{
		"ids": ids,
	})
	if started.Status != http.StatusAccepted {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", started.Status, http.StatusAccepted, started.Raw)
	}
	job, ok := started.Body["job"].(map[string]any)
	if !ok {
		t.Fatalf("响应缺少 job：%s", started.Raw)
	}
	jobID, _ := job["id"].(string)
	if jobID == "" {
		t.Fatalf("任务缺少 id：%s", started.Raw)
	}
	if job["total"] != float64(2) {
		t.Errorf("任务 total = %v, want 2", job["total"])
	}

	var final map[string]any
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := doJSON(t, server, http.MethodGet, "/api/monitors/bulk/check/"+jobID, nil)
		if got.Status != http.StatusOK {
			t.Fatalf("查询任务状态码 = %d（正文：%s）", got.Status, got.Raw)
		}
		snapshot, ok := got.Body["job"].(map[string]any)
		if !ok {
			t.Fatalf("查询响应缺少 job：%s", got.Raw)
		}
		if snapshot["running"] == false {
			final = snapshot
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待批量检测任务完成超时：%s", got.Raw)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if final["done"] != float64(2) || final["succeeded"] != float64(2) || final["failed"] != float64(0) {
		t.Errorf("任务结论不符：%v", final)
	}
	if final["finishedAt"] == nil {
		t.Errorf("已完成任务应带 finishedAt：%v", final)
	}
	items, ok := final["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %v, want 长度 2 的数组", final["items"])
	}
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		if item["done"] != true || item["status"] == nil || item["error"] != nil {
			t.Errorf("检测项状态不符：%v", item)
		}
	}

	// 不存在的监控项计入失败但不影响整体任务
	withMissing := doJSON(t, server, http.MethodPost, "/api/monitors/bulk/check", map[string]any{
		"ids": []any{ids[0], 999999},
	})
	if withMissing.Status != http.StatusAccepted {
		t.Fatalf("含不存在 ID 的批量检测状态码 = %d", withMissing.Status)
	}
	missingJob := withMissing.Body["job"].(map[string]any)
	if missingJob["failed"] != float64(1) || missingJob["total"] != float64(2) {
		t.Errorf("含不存在 ID 的任务初始统计不符：%v", missingJob)
	}

	for _, payload := range []map[string]any{
		{"ids": []any{}},
		{"ids": []any{0}},
		{"ids": []any{"abc"}},
		{},
	} {
		bad := doJSON(t, server, http.MethodPost, "/api/monitors/bulk/check", payload)
		if bad.Status != http.StatusBadRequest {
			t.Errorf("非法入参 %v 状态码 = %d, want 400", payload, bad.Status)
		}
	}

	notFound := doJSON(t, server, http.MethodGet, "/api/monitors/bulk/check/not-exist", nil)
	if notFound.Status != http.StatusNotFound {
		t.Errorf("不存在任务状态码 = %d, want 404", notFound.Status)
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

// TestManualExpiryCreate 手动到期监控的创建、校验与内网地址豁免。
func TestManualExpiryCreate(t *testing.T) {
	server, _ := newTestServer(t)
	// newTestServer 默认禁止内网地址；手动到期项不发起网络连接，应当允许填内网资产地址。
	date := time.Now().UTC().AddDate(0, 0, 40).Format("2006-01-02")

	response := doJSON(t, server, http.MethodPost, "/api/monitors", map[string]any{
		"name":              "生产数据库服务器",
		"host":              "10.0.0.5",
		"check_type":        "manual",
		"manual_expires_at": date,
		"frequency_minutes": 1440,
	})
	if response.Status != http.StatusCreated {
		t.Fatalf("状态码 = %d, want %d（正文：%s）", response.Status, http.StatusCreated, response.Raw)
	}
	monitor, ok := response.Body["monitor"].(map[string]any)
	if !ok {
		t.Fatalf("响应缺少 monitor：%v", response.Body)
	}
	if monitor["check_type"] != "manual" {
		t.Errorf("check_type = %v, want manual", monitor["check_type"])
	}
	wantISO := date + "T00:00:00.000Z"
	if monitor["manual_expires_at"] != wantISO {
		t.Errorf("manual_expires_at = %v, want %s", monitor["manual_expires_at"], wantISO)
	}

	invalidCases := []struct {
		name    string
		payload map[string]any
	}{
		{
			name: "手动类型缺少到期时间",
			payload: map[string]any{
				"name": "缺日期", "host": "prod-01", "check_type": "manual",
			},
		},
		{
			name: "TLS 类型带到期时间",
			payload: map[string]any{
				"name": "混用", "host": "example.com", "check_type": "tls", "manual_expires_at": date,
			},
		},
		{
			name: "非法的到期日期",
			payload: map[string]any{
				"name": "坏日期", "host": "prod-01", "check_type": "manual", "manual_expires_at": "2027-02-30",
			},
		},
		{
			name: "未知的检查类型",
			payload: map[string]any{
				"name": "未知类型", "host": "example.com", "check_type": "ping",
			},
		},
	}
	for _, test := range invalidCases {
		t.Run(test.name, func(t *testing.T) {
			bad := doJSON(t, server, http.MethodPost, "/api/monitors", test.payload)
			if bad.Status != http.StatusBadRequest {
				t.Errorf("状态码 = %d, want %d（正文：%s）", bad.Status, http.StatusBadRequest, bad.Raw)
			}
		})
	}
}

// TestManualExpiryCheckAndEvents 手动到期项的检测、事件文案与档位推进。
func TestManualExpiryCheckAndEvents(t *testing.T) {
	server, _ := newTestServer(t)
	farDate := time.Now().UTC().AddDate(0, 0, 40).Format("2006-01-02")

	created := doJSON(t, server, http.MethodPost, "/api/monitors", map[string]any{
		"name": "云服务器续费", "host": "ecs-prod-01", "check_type": "manual",
		"manual_expires_at": farDate,
	})
	if created.Status != http.StatusCreated {
		t.Fatalf("创建失败：%d %s", created.Status, created.Raw)
	}
	id := monitorIDOf(t, created.Body)

	// 首次检测：40 天后到期，healthy，不产生事件与证书记录
	first := doJSON(t, server, http.MethodPost, "/api/monitors/"+itoa(id)+"/check", nil)
	if first.Status != http.StatusOK {
		t.Fatalf("检测失败：%d %s", first.Status, first.Raw)
	}
	outcome := first.Body["outcome"].(map[string]any)
	if outcome["status"] != "healthy" {
		t.Errorf("status = %v, want healthy", outcome["status"])
	}
	if outcome["eventId"] != nil {
		t.Errorf("首次健康检测不应产生事件，eventId = %v", outcome["eventId"])
	}
	detail := doJSON(t, server, http.MethodGet, "/api/monitors/"+itoa(id), nil)
	certs := detail.Body["certificates"].([]any)
	if len(certs) != 0 {
		t.Errorf("手动到期项不应产生证书采集记录，got %d", len(certs))
	}

	// 改期为 5 天后：立即重置档位，检测应产生状态变更事件，文案不带「证书」
	soonDate := time.Now().UTC().AddDate(0, 0, 5).Format("2006-01-02")
	patched := doJSON(t, server, http.MethodPatch, "/api/monitors/"+itoa(id), map[string]any{
		"manual_expires_at": soonDate,
	})
	if patched.Status != http.StatusOK {
		t.Fatalf("改期失败：%d %s", patched.Status, patched.Raw)
	}
	updated := patched.Body["monitor"].(map[string]any)
	if updated["current_tier"] != nil {
		t.Errorf("改期后 current_tier 应重置为 nil，got %v", updated["current_tier"])
	}
	if updated["next_check_at"] == nil {
		t.Errorf("改期后应安排立即重检，next_check_at 为空")
	}

	second := doJSON(t, server, http.MethodPost, "/api/monitors/"+itoa(id)+"/check", nil)
	if second.Status != http.StatusOK {
		t.Fatalf("检测失败：%d %s", second.Status, second.Raw)
	}
	outcome = second.Body["outcome"].(map[string]any)
	if outcome["status"] != "expiring_soon" || outcome["tier"].(float64) != 7 {
		t.Errorf("status/tier = %v/%v, want expiring_soon/7", outcome["status"], outcome["tier"])
	}
	eventID := outcome["eventId"].(float64)
	events := doJSON(t, server, http.MethodGet, "/api/events", nil)
	found := false
	for _, raw := range events.Body["items"].([]any) {
		event := raw.(map[string]any)
		if event["id"].(float64) != eventID {
			continue
		}
		found = true
		title := event["title"].(string)
		message := event["message"].(string)
		if strings.Contains(title, "证书") || strings.Contains(message, "证书") {
			t.Errorf("手动到期事件文案不应提到证书：%s / %s", title, message)
		}
		if !strings.Contains(title, "到期状态变更为") {
			t.Errorf("事件标题不符合预期：%s", title)
		}
	}
	if !found {
		t.Errorf("未找到事件 %v", eventID)
	}

	// 再改到 2 天后：档位从 7 推进到 3，应单独产生到期预警事件
	criticalDate := time.Now().UTC().AddDate(0, 0, 2).Format("2006-01-02")
	if patched := doJSON(t, server, http.MethodPatch, "/api/monitors/"+itoa(id), map[string]any{
		"manual_expires_at": criticalDate,
	}); patched.Status != http.StatusOK {
		t.Fatalf("二次改期失败：%d %s", patched.Status, patched.Raw)
	}
	third := doJSON(t, server, http.MethodPost, "/api/monitors/"+itoa(id)+"/check", nil)
	outcome = third.Body["outcome"].(map[string]any)
	if outcome["tier"].(float64) != 3 {
		t.Errorf("tier = %v, want 3", outcome["tier"])
	}
	events = doJSON(t, server, http.MethodGet, "/api/events", nil)
	foundTierEvent := false
	for _, raw := range events.Body["items"].([]any) {
		event := raw.(map[string]any)
		if event["type"] == "expiry_threshold" {
			foundTierEvent = true
			if title := event["title"].(string); !strings.Contains(title, "进入 3 天到期预警") {
				t.Errorf("档位推进事件标题 = %s", title)
			}
		}
	}
	if !foundTierEvent {
		t.Errorf("未产生档位推进事件")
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
