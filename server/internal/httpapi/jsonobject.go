package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

// ---------------------------------------------------------------- 有序 JSON 对象

// jsonObject 是一个保持键顺序的 JSON 对象。
//
// TypeScript 版把渠道配置原样存成 JSON 文本，响应时再 JSON.parse 回来输出，
// 因此键的顺序是「用户提交时的顺序」。Go 的 map 无序，encoding/json 还会把
// map 的键按字典序重排一遍，直接用 map 会让响应字节与原版对不上。
// 这里用有序结构复刻 JS 对象的插入序语义。
type jsonObject struct {
	keys   []string
	values map[string]any
}

// newJSONObject 构造一个空对象。
func newJSONObject() *jsonObject {
	return &jsonObject{values: map[string]any{}}
}

// Get 取值，第二个返回值表示键是否存在。
func (o *jsonObject) Get(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	value, ok := o.values[key]
	return value, ok
}

// Has 判断键是否存在。
func (o *jsonObject) Has(key string) bool {
	_, ok := o.Get(key)
	return ok
}

// Set 写入。
//
// 键已存在时覆盖取值但保留原来的位置，新键追加到末尾——与 JS 对象一致。
func (o *jsonObject) Set(key string, value any) {
	if o.values == nil {
		o.values = map[string]any{}
	}
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

// Delete 删除键。
func (o *jsonObject) Delete(key string) {
	if o == nil {
		return
	}
	if _, ok := o.values[key]; !ok {
		return
	}
	delete(o.values, key)
	for index, existing := range o.keys {
		if existing == key {
			o.keys = append(o.keys[:index], o.keys[index+1:]...)
			break
		}
	}
}

// Keys 按顺序返回所有键。
func (o *jsonObject) Keys() []string {
	if o == nil {
		return nil
	}
	keys := make([]string, len(o.keys))
	copy(keys, o.keys)
	return keys
}

// Clone 复制一份。
func (o *jsonObject) Clone() *jsonObject {
	clone := newJSONObject()
	if o == nil {
		return clone
	}
	for _, key := range o.keys {
		clone.Set(key, o.values[key])
	}
	return clone
}

// Map 转成普通 map（递归），供参数校验与通知适配器使用。
func (o *jsonObject) Map() map[string]any {
	result := map[string]any{}
	if o == nil {
		return result
	}
	for _, key := range o.keys {
		result[key] = toPlainValue(o.values[key])
	}
	return result
}

// toPlainValue 把有序对象转回普通 map / 切片。
func toPlainValue(value any) any {
	switch typed := value.(type) {
	case *jsonObject:
		return typed.Map()
	case []any:
		items := make([]any, len(typed))
		for index, item := range typed {
			items[index] = toPlainValue(item)
		}
		return items
	default:
		return value
	}
}

// MarshalJSON 按键的顺序输出。
//
// 不用 encoding/json 的默认 map 编码（那会按字典序排序），
// 也不做 HTML 转义——TypeScript 的 JSON.stringify 不转义 < > &。
func (o *jsonObject) MarshalJSON() ([]byte, error) {
	if o == nil {
		return []byte("null"), nil
	}

	var buffer bytes.Buffer
	buffer.WriteByte('{')
	for index, key := range o.keys {
		if index > 0 {
			buffer.WriteByte(',')
		}
		encodedKey, err := marshalNoEscape(key)
		if err != nil {
			return nil, err
		}
		buffer.Write(encodedKey)
		buffer.WriteByte(':')
		encodedValue, err := marshalNoEscape(o.values[key])
		if err != nil {
			return nil, err
		}
		buffer.Write(encodedValue)
	}
	buffer.WriteByte('}')
	return buffer.Bytes(), nil
}

// marshalNoEscape 序列化一个值，不做 HTML 转义，也不带尾随换行。
func marshalNoEscape(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buffer.Bytes(), "\n"), nil
}

// ---------------------------------------------------------------- 解析

// parseJSONObject 按键的顺序解析一个 JSON 对象。
//
// 嵌套的对象也会保持顺序（解析成 *jsonObject），
// 数组里的对象同样处理。
func parseJSONObject(data []byte) (*jsonObject, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if delimiter, ok := token.(json.Delim); !ok || delimiter != '{' {
		return nil, fmt.Errorf("不是 JSON 对象")
	}

	object := newJSONObject()
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, fmt.Errorf("对象键不是字符串")
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, err
		}
		value, err := decodeJSONValue(raw)
		if err != nil {
			return nil, err
		}
		object.Set(key, value)
	}
	return object, nil
}

// decodeJSONValue 解析一个 JSON 值；对象保持键顺序。
func decodeJSONValue(raw json.RawMessage) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}

	switch trimmed[0] {
	case '{':
		return parseJSONObject(trimmed)
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, err
		}
		values := make([]any, 0, len(items))
		for _, item := range items {
			value, err := decodeJSONValue(item)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		return values, nil
	default:
		var value any
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return nil, err
		}
		return value, nil
	}
}

// splitTopLevelObject 把一个 JSON 对象拆成「键 -> 原始值文本」。
func splitTopLevelObject(data []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if delimiter, ok := token.(json.Delim); !ok || delimiter != '{' {
		return nil, fmt.Errorf("不是 JSON 对象")
	}

	fields := map[string]json.RawMessage{}
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, fmt.Errorf("对象键不是字符串")
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, err
		}
		fields[key] = raw
	}
	return fields, nil
}

// rawArrayElement 取数组的第 index 个元素的原始文本。
func rawArrayElement(data []byte, index int) (json.RawMessage, bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return nil, false
	}
	if delimiter, ok := token.(json.Delim); !ok || delimiter != '[' {
		return nil, false
	}

	for position := 0; decoder.More(); position++ {
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, false
		}
		if position == index {
			return raw, true
		}
	}
	return nil, false
}

// objectFromMap 用普通 map 构造有序对象（键按字典序，仅作兜底）。
func objectFromMap(values map[string]any) *jsonObject {
	object := newJSONObject()
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		object.Set(key, values[key])
	}
	return object
}
