package lib

import "testing"

func TestClampLimit(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		fallback int
		max      int
		want     int
	}{
		// 正常取值
		{name: "普通数字", raw: "12", fallback: 50, max: 200, want: 12},
		{name: "前后空白被跳过", raw: "  42  ", fallback: 50, max: 200, want: 42},
		{name: "带正号", raw: "+7", fallback: 50, max: 200, want: 7},
		{name: "前导零", raw: "007", fallback: 50, max: 200, want: 7},
		// parseInt 允许尾部残留非数字
		{name: "尾部残留字符", raw: "12abc", fallback: 50, max: 200, want: 12},
		{name: "小数点截断", raw: "3.9", fallback: 50, max: 200, want: 3},
		{name: "科学计数法只取整数部分", raw: "1e3", fallback: 50, max: 200, want: 1},
		// 解析不出数字时用 fallback
		{name: "空串", raw: "", fallback: 50, max: 200, want: 50},
		{name: "纯空白", raw: "   ", fallback: 50, max: 200, want: 50},
		{name: "非数字", raw: "abc", fallback: 50, max: 200, want: 50},
		{name: "只有符号", raw: "+", fallback: 50, max: 200, want: 50},
		{name: "无穷大", raw: "Infinity", fallback: 50, max: 200, want: 50},
		// 小于 1 时用 fallback
		{name: "零", raw: "0", fallback: 50, max: 200, want: 50},
		{name: "负零", raw: "-0", fallback: 50, max: 200, want: 50},
		{name: "负数", raw: "-5", fallback: 50, max: 200, want: 50},
		{name: "十六进制前缀按十进制解析", raw: "0x10", fallback: 50, max: 200, want: 50},
		// 超过上限时夹到上限
		{name: "超过上限", raw: "999", fallback: 50, max: 200, want: 200},
		{name: "正好是上限", raw: "200", fallback: 50, max: 200, want: 200},
		{name: "超长数字", raw: "99999999999999999999", fallback: 50, max: 200, want: 200},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := ClampLimit(test.raw, test.fallback, test.max); got != test.want {
				t.Errorf("ClampLimit(%q, %d, %d) = %d, want %d", test.raw, test.fallback, test.max, got, test.want)
			}
		})
	}
}
