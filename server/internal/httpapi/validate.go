package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------- 错误

// httpError 带 HTTP 状态码的错误，由统一错误处理器转成 JSON 响应。
type httpError struct {
	status  int
	message string
}

func (e *httpError) Error() string {
	return e.message
}

// newHTTPError 构造带状态码的错误。
func newHTTPError(status int, format string, args ...any) *httpError {
	return &httpError{status: status, message: fmt.Sprintf(format, args...)}
}

// writeJSON 输出 JSON 响应。
//
// 不带尾随换行：TypeScript 版用 JSON.stringify 输出，响应体末尾没有换行，
// 这里保持一致，响应字节才能逐字节对齐。
func writeJSON(w http.ResponseWriter, status int, payload any) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"服务器内部错误"}`))
		return
	}

	body := bytes.TrimRight(buffer.Bytes(), "\n")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// writeError 输出错误响应。
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// writeErrorResponse 输出带状态码的错误响应。
func writeErrorResponse(w http.ResponseWriter, err *httpError) {
	writeError(w, err.status, err.message)
}

// ---------------------------------------------------------------- 请求体

// requestBody 解析后的请求体。
//
// 保留原始 map 是为了区分「字段没传」与「字段显式传了 null」，
// PATCH 接口里这两种语义完全不同。
//
// 同时保留原始字节，是为了把渠道配置按用户提交的键顺序取回来
// （TypeScript 版把请求体原样 JSON.stringify，键序不变）。
type requestBody struct {
	raw   map[string]any
	bytes []byte
}

// decodeBody 读取并解析请求体。
//
// 空 body 一律按空对象处理；content-type 不是 JSON 且 body 非空时返回 415。
func decodeBody(r *http.Request) (requestBody, *httpError) {
	limited := http.MaxBytesReader(nil, r.Body, 8<<20)
	raw := []byte{}
	buffer := make([]byte, 32*1024)
	for {
		n, err := limited.Read(buffer)
		if n > 0 {
			raw = append(raw, buffer[:n]...)
		}
		if err != nil {
			break
		}
	}

	if len(strings.TrimSpace(string(raw))) == 0 {
		return requestBody{raw: map[string]any{}}, nil
	}

	contentType := r.Header.Get("Content-Type")
	mediaType := contentType
	if index := strings.Index(mediaType, ";"); index >= 0 {
		mediaType = mediaType[:index]
	}
	mediaType = strings.TrimSpace(strings.ToLower(mediaType))
	if mediaType != "" && mediaType != "application/json" {
		return requestBody{}, newHTTPError(http.StatusUnsupportedMediaType, "不支持的请求体格式，请使用 application/json")
	}

	parsed := map[string]any{}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return requestBody{}, newHTTPError(http.StatusBadRequest, "请求体不是合法的 JSON")
	}
	return requestBody{raw: parsed, bytes: raw}, nil
}

// field 取字段的原始值，第二个返回值表示字段是否存在。
func (b requestBody) field(key string) (any, bool) {
	value, ok := b.raw[key]
	return value, ok
}

// orderedField 按键顺序取出字段里的 JSON 对象。
//
// 取不到（没有原始字节、字段缺失、字段不是对象）时返回 false，
// 调用方退回用普通 map 处理。
func (b requestBody) orderedField(key string) (*jsonObject, bool) {
	if len(b.bytes) == 0 {
		return nil, false
	}
	fields, err := splitTopLevelObject(b.bytes)
	if err != nil {
		return nil, false
	}
	raw, ok := fields[key]
	if !ok {
		return nil, false
	}
	object, err := parseJSONObject(raw)
	if err != nil {
		return nil, false
	}
	return object, true
}

// ---------------------------------------------------------------- 校验

// undefinedValue 表示字段缺失，用于复刻 zod 的 "received undefined"。
type undefinedValue struct{}

// zodIssue 一条参数校验问题。
type zodIssue struct {
	Path    string
	Message string
}

// validator 收集参数校验问题。
//
// 文案与 TypeScript 版使用的 zod v4 保持一致，便于前后端对照排查。
//
// prefix 是当前的嵌套层级（数组元素、对象字段），拼在错误路径前面，
// 对应 zod 的 issue.path。
type validator struct {
	issues *[]zodIssue
	prefix string
}

// newValidator 构造一个校验器。
func newValidator() *validator {
	issues := &[]zodIssue{}
	return &validator{issues: issues}
}

// at 返回一个带前缀的子校验器，用于嵌套层级。
func (v *validator) at(prefix string) *validator {
	return &validator{issues: v.issues, prefix: v.prefix + prefix + "."}
}

// path 拼出完整的字段路径。
func (v *validator) path(key string) string {
	return v.prefix + key
}

// add 记录一条问题。
func (v *validator) add(path string, message string) {
	*v.issues = append(*v.issues, zodIssue{Path: path, Message: message})
}

// invalidType 记录类型不匹配。
func (v *validator) invalidType(key string, expected string, received any) {
	v.add(v.path(key), "Invalid input: expected "+expected+", received "+jsonTypeName(received))
}

// invalidOption 记录枚举取值不匹配。
func (v *validator) invalidOption(key string, options ...string) {
	quoted := make([]string, 0, len(options))
	for _, option := range options {
		quoted = append(quoted, `"`+option+`"`)
	}
	v.add(v.path(key), "Invalid option: expected one of "+strings.Join(quoted, "|"))
}

// failed 把收集到的问题拼成一个错误；没有问题时返回 nil。
func (v *validator) failed() *httpError {
	if len(*v.issues) == 0 {
		return nil
	}
	parts := make([]string, 0, len(*v.issues))
	for _, issue := range *v.issues {
		path := issue.Path
		if path == "" {
			path = "(root)"
		}
		parts = append(parts, path+": "+issue.Message)
	}
	return newHTTPError(http.StatusBadRequest, "请求参数不合法：%s", strings.Join(parts, "; "))
}

// jsonTypeName 复刻 zod 的类型名。
func jsonTypeName(value any) string {
	switch value.(type) {
	case undefinedValue:
		return "undefined"
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64, float32, int, int64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return "unknown"
	}
}

// utf16Length 字符串长度，按 UTF-16 码元计，与 JS 的 String.length 一致。
func utf16Length(value string) int {
	length := 0
	for _, r := range value {
		if r > 0xFFFF {
			length += 2
		} else {
			length++
		}
	}
	return length
}

// checkString 校验字符串内容。
func (v *validator) checkString(key string, raw any, min int, max int) (string, bool) {
	text, ok := raw.(string)
	if !ok {
		v.invalidType(key, "string", raw)
		return "", false
	}
	length := utf16Length(text)
	if min > 0 && length < min {
		v.add(v.path(key), fmt.Sprintf("Too small: expected string to have >=%d characters", min))
		return "", false
	}
	if max > 0 && length > max {
		v.add(v.path(key), fmt.Sprintf("Too big: expected string to have <=%d characters", max))
		return "", false
	}
	return text, true
}

// checkNumber 校验数字（必须是整数且落在范围内）。
func (v *validator) checkNumber(key string, raw any, min int, max int) (int, bool) {
	number, ok := raw.(float64)
	if !ok {
		v.invalidType(key, "number", raw)
		return 0, false
	}
	if number != math.Trunc(number) {
		v.invalidType(key, "int", number)
		return 0, false
	}
	if number < float64(min) {
		v.add(v.path(key), fmt.Sprintf("Too small: expected number to be >=%d", min))
		return 0, false
	}
	if number > float64(max) {
		v.add(v.path(key), fmt.Sprintf("Too big: expected number to be <=%d", max))
		return 0, false
	}
	return int(number), true
}

// checkBool 校验布尔值。
func (v *validator) checkBool(key string, raw any) (bool, bool) {
	flag, ok := raw.(bool)
	if !ok {
		v.invalidType(key, "boolean", raw)
		return false, false
	}
	return flag, true
}

// checkEnum 校验枚举取值。
func (v *validator) checkEnum(key string, raw any, options ...string) (string, bool) {
	text, ok := raw.(string)
	if !ok {
		v.invalidType(key, "string", raw)
		return "", false
	}
	for _, option := range options {
		if option == text {
			return text, true
		}
	}
	v.invalidOption(key, options...)
	return "", false
}

// checkRecord 校验对象（zod 的 record）。
func (v *validator) checkRecord(key string, raw any) (map[string]any, bool) {
	object, ok := raw.(map[string]any)
	if !ok {
		v.invalidType(key, "record", raw)
		return nil, false
	}
	return object, true
}

// checkArray 校验数组。
func (v *validator) checkArray(key string, raw any, min int, max int) ([]any, bool) {
	items, ok := raw.([]any)
	if !ok {
		v.invalidType(key, "array", raw)
		return nil, false
	}
	if min > 0 && len(items) < min {
		v.add(v.path(key), fmt.Sprintf("Too small: expected array to have >=%d items", min))
		return nil, false
	}
	if max > 0 && len(items) > max {
		v.add(v.path(key), fmt.Sprintf("Too big: expected array to have <=%d items", max))
		return nil, false
	}
	return items, true
}

// ---------------------------------------------------------------- 字段读取

// requiredString 读取必填字符串，缺失或非法时记录问题。
func (v *validator) requiredString(body requestBody, key string, min int, max int) string {
	raw, ok := body.field(key)
	if !ok {
		v.invalidType(key, "string", undefinedValue{})
		return ""
	}
	text, _ := v.checkString(key, raw, min, max)
	return text
}

// optionalString 读取可选字符串。
//
// 返回值：值、是否出现、是否合法。字段没传时值为空且出现为 false；
// 显式传 null 时视为置空（出现为 true，值为空）。
func (v *validator) optionalString(body requestBody, key string, min int, max int) (*string, bool, bool) {
	raw, ok := body.field(key)
	if !ok {
		return nil, false, true
	}
	if raw == nil {
		return nil, true, true
	}
	text, valid := v.checkString(key, raw, min, max)
	if !valid {
		return nil, true, false
	}
	return &text, true, true
}

// plainString 读取可选字符串，但不允许显式传 null。
func (v *validator) plainString(body requestBody, key string, min int, max int) (*string, bool, bool) {
	raw, ok := body.field(key)
	if !ok {
		return nil, false, true
	}
	if raw == nil {
		v.invalidType(key, "string", nil)
		return nil, true, false
	}
	text, valid := v.checkString(key, raw, min, max)
	if !valid {
		return nil, true, false
	}
	return &text, true, true
}

// optionalInt 读取可选整数。
func (v *validator) optionalInt(body requestBody, key string, min int, max int) (*int, bool, bool) {
	raw, ok := body.field(key)
	if !ok {
		return nil, false, true
	}
	number, valid := v.checkNumber(key, raw, min, max)
	if !valid {
		return nil, true, false
	}
	return &number, true, true
}

// nullableInt 读取可为 null 的整数。
//
// threshold_days 这类字段允许显式传 null（表示清空）。
func (v *validator) nullableInt(body requestBody, key string, min int, max int) (*int, bool, bool) {
	raw, ok := body.field(key)
	if !ok {
		return nil, false, true
	}
	if raw == nil {
		return nil, true, true
	}
	number, valid := v.checkNumber(key, raw, min, max)
	if !valid {
		return nil, true, false
	}
	return &number, true, true
}

// optionalBool 读取可选布尔值。
func (v *validator) optionalBool(body requestBody, key string) (*bool, bool, bool) {
	raw, ok := body.field(key)
	if !ok {
		return nil, false, true
	}
	flag, valid := v.checkBool(key, raw)
	if !valid {
		return nil, true, false
	}
	return &flag, true, true
}

// optionalRecord 读取可选对象。
func (v *validator) optionalRecord(body requestBody, key string) (map[string]any, bool, bool) {
	raw, ok := body.field(key)
	if !ok {
		return nil, false, true
	}
	object, valid := v.checkRecord(key, raw)
	if !valid {
		return nil, true, false
	}
	return object, true, true
}

// pathID 读取路径参数里的数字 ID。
func pathID(r *http.Request, name string) (int64, *httpError) {
	raw := r.PathValue(name)
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, newHTTPError(http.StatusBadRequest, "请求参数不合法：%s: Invalid input: expected int, received string", name)
	}
	return id, nil
}
