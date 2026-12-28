package lib

import (
	"math"
	"unicode"
)

// ClampLimit 归一化分页参数。
//
// 必须夹在 1..max 之间：SQLite 里 `LIMIT -1` 表示「不限制」，
// 直接把请求参数透传给 LIMIT 会让 ?limit=-1 返回全表。
//
// 解析语义对齐 JS 的 `Number.parseInt(raw, 10)`：跳过前导空白与可选正负号后
// 取连续数字，允许尾部残留非数字字符（如 `12abc` → 12）；
// 解析不出数字、结果小于 1 时返回 fallback，否则取 min(结果, max)。
func ClampLimit(raw string, fallback int, max int) int {
	parsed, ok := parseInt10(raw)
	if !ok {
		return fallback
	}
	if parsed < 1 {
		return fallback
	}
	if parsed > max {
		return max
	}
	return parsed
}

// parseInt10 复刻 JS 的 `Number.parseInt(raw, 10)`。
//
// 第二个返回值表示是否成功解析出数字，失败时第一个返回值为 0。
func parseInt10(raw string) (int, bool) {
	runes := []rune(raw)

	index := 0
	for index < len(runes) && unicode.IsSpace(runes[index]) {
		index++
	}

	sign := 1
	if index < len(runes) && (runes[index] == '+' || runes[index] == '-') {
		if runes[index] == '-' {
			sign = -1
		}
		index++
	}

	start := index
	value := 0
	for index < len(runes) && runes[index] >= '0' && runes[index] <= '9' {
		digit := int(runes[index] - '0')
		// 溢出时截断到 int 上限即可：结果一定大于 max，最终会被夹住。
		if value > (math.MaxInt-digit)/10 {
			return sign * math.MaxInt, true
		}
		value = value*10 + digit
		index++
	}

	// 没有连续数字时 parseInt 返回 NaN。
	if index == start {
		return 0, false
	}

	return sign * value, true
}
