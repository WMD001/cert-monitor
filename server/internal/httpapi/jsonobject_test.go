package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestParseJSONObjectKeepsOrder 解析对象时要保留键的插入顺序。
func TestParseJSONObjectKeepsOrder(t *testing.T) {
	object, err := parseJSONObject([]byte(`{"url":"https://example.com","secret":"shh","port":465}`))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}

	want := []string{"url", "secret", "port"}
	got := object.Keys()
	if len(got) != len(want) {
		t.Fatalf("键数量 = %d, want %d", len(got), len(want))
	}
	for index, key := range want {
		if got[index] != key {
			t.Errorf("第 %d 个键 = %q, want %q", index, got[index], key)
		}
	}

	encoded, err := object.MarshalJSON()
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if string(encoded) != `{"url":"https://example.com","secret":"shh","port":465}` {
		t.Errorf("序列化结果 = %s", encoded)
	}
}

// TestJSONObjectNestedOrder 嵌套对象也要保持顺序。
func TestJSONObjectNestedOrder(t *testing.T) {
	object, err := parseJSONObject([]byte(`{"headers":{"b":"2","a":"1"},"method":"POST"}`))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	encoded, err := object.MarshalJSON()
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if string(encoded) != `{"headers":{"b":"2","a":"1"},"method":"POST"}` {
		t.Errorf("序列化结果 = %s", encoded)
	}
}

// TestJSONObjectSetKeepsPosition 覆盖已有键时保留原来的位置。
func TestJSONObjectSetKeepsPosition(t *testing.T) {
	object := newJSONObject()
	object.Set("a", 1)
	object.Set("b", 2)
	object.Set("a", 3)
	object.Set("c", 4)

	encoded, err := object.MarshalJSON()
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if string(encoded) != `{"a":3,"b":2,"c":4}` {
		t.Errorf("序列化结果 = %s", encoded)
	}
}

// TestJSONObjectDelete 删键后剩下的顺序不变。
func TestJSONObjectDelete(t *testing.T) {
	object := newJSONObject()
	object.Set("a", 1)
	object.Set("b", 2)
	object.Set("c", 3)
	object.Delete("b")
	object.Delete("missing")

	encoded, err := object.MarshalJSON()
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if string(encoded) != `{"a":1,"c":3}` {
		t.Errorf("序列化结果 = %s", encoded)
	}
}

// TestMergeChannelConfig 合并语义与 JS 的 { ...existing, ...incoming } 一致。
func TestMergeChannelConfig(t *testing.T) {
	existing := `{"host":"smtp.example.com","port":465,"pass":"real-secret","user":"a@example.com"}`
	incoming, err := parseJSONObject([]byte(`{"port":25,"pass":"***","user":"b@example.com"}`))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}

	merged := mergeChannelConfig(existing, incoming)
	encoded, err := merged.MarshalJSON()
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}

	// 已有键保留位置（host, port, pass, user），pass 用库里的真值回填。
	want := `{"host":"smtp.example.com","port":25,"pass":"real-secret","user":"b@example.com"}`
	if string(encoded) != want {
		t.Errorf("合并结果 = %s, want %s", encoded, want)
	}
}

// TestMergeChannelConfigKeepsSecret 值为 *** 的敏感字段要沿用库中原值。
func TestMergeChannelConfigKeepsSecret(t *testing.T) {
	existing := `{"url":"https://example.com/hook","secret":"shh"}`
	incoming, err := parseJSONObject([]byte(`{"secret":"***"}`))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}

	merged := mergeChannelConfig(existing, incoming)
	value, ok := merged.Get("secret")
	if !ok {
		t.Fatal("合并后没有 secret 字段")
	}
	if value != "shh" {
		t.Errorf("secret = %v, want \"shh\"", value)
	}
}

// TestSanitizeConfig 脱敏要保持顺序，并把空值的敏感字段删掉。
func TestSanitizeConfig(t *testing.T) {
	sanitized := sanitizeConfig(`{"url":"https://example.com/hook","secret":"shh","method":"POST"}`)
	encoded, err := json.Marshal(sanitized)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if string(encoded) != `{"url":"https://example.com/hook","secret":"***","method":"POST"}` {
		t.Errorf("脱敏结果 = %s", encoded)
	}

	// 值为空串时整个字段消失（与原版把值设成 undefined 等价）。
	sanitized = sanitizeConfig(`{"url":"https://example.com/hook","secret":""}`)
	encoded, err = json.Marshal(sanitized)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if string(encoded) != `{"url":"https://example.com/hook"}` {
		t.Errorf("脱敏结果 = %s", encoded)
	}
}

// TestBuildExportConfig 导出默认剔除敏感字段，且保持顺序。
func TestBuildExportConfig(t *testing.T) {
	raw := `{"url":"https://example.com/hook","secret":"shh","method":"POST"}`

	safe := buildExportConfig(raw, false)
	encoded, err := json.Marshal(safe)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if string(encoded) != `{"url":"https://example.com/hook","method":"POST"}` {
		t.Errorf("导出结果 = %s", encoded)
	}

	full := buildExportConfig(raw, true)
	encoded, err = json.Marshal(full)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if string(encoded) != raw {
		t.Errorf("含密钥导出结果 = %s", encoded)
	}
}

// TestWriteJSONNoTrailingNewline 响应体末尾不能有多余的换行。
//
// 原版用 JSON.stringify 输出，没有尾随换行；Go 的 Encoder.Encode 会加一个，
// 这里用 writeJSON 时已经去掉了，测试守住这个约定。
func TestWriteJSONNoTrailingNewline(t *testing.T) {
	recorder := &captureWriter{header: http.Header{}}
	writeJSON(recorder, 200, map[string]string{"ok": "yes"})

	if strings.HasSuffix(recorder.body.String(), "\n") {
		t.Errorf("响应体末尾有多余换行：%q", recorder.body.String())
	}
	if recorder.body.String() != `{"ok":"yes"}` {
		t.Errorf("响应体 = %q", recorder.body.String())
	}
}

// captureWriter 收集响应内容的测试用 ResponseWriter。
type captureWriter struct {
	header http.Header
	body   strings.Builder
	status int
}

func (w *captureWriter) Header() http.Header { return w.header }

func (w *captureWriter) Write(data []byte) (int, error) { return w.body.Write(data) }

func (w *captureWriter) WriteHeader(status int) { w.status = status }
