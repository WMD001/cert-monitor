package lib

import (
	"encoding/json"
	"strings"
	"testing"
)

// bulkOptions 是 TS 测试里用的默认选项：defaultPort: 443。
var bulkOptions = ParseOptions{DefaultPort: 443}

// equalTargets 比较目标列表，空列表与 nil 视为相同。
func equalTargets(got []BulkTarget, want []BulkTarget) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

// equalStrings 比较字符串列表，空列表与 nil 视为相同。
func equalStrings(got []string, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

// equalInvalid 比较非法条目列表，空列表与 nil 视为相同。
func equalInvalid(got []BulkInvalid, want []BulkInvalid) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

func TestParseBulkInput(t *testing.T) {
	invalidReason := "域名格式不合法：只允许字母、数字、点、横线与下划线"

	tests := []struct {
		name          string
		input         string
		options       ParseOptions
		wantTotal     int
		wantTargets   []BulkTarget
		wantDuplicate []string
		wantInvalid   []BulkInvalid
		wantTruncated bool
	}{
		{
			name:      "每行一个域名",
			input:     "example.com\nexample.org\n",
			options:   bulkOptions,
			wantTotal: 2,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
				{Host: "example.org", Port: 443, Name: "example.org"},
			},
		},
		{
			name:      "逗号 / 中文逗号 / 分号 / 空格分隔",
			input:     "a.com, b.com，c.com；d.com e.com",
			options:   bulkOptions,
			wantTotal: 5,
			wantTargets: []BulkTarget{
				{Host: "a.com", Port: 443, Name: "a.com"},
				{Host: "b.com", Port: 443, Name: "b.com"},
				{Host: "c.com", Port: 443, Name: "c.com"},
				{Host: "d.com", Port: 443, Name: "d.com"},
				{Host: "e.com", Port: 443, Name: "e.com"},
			},
		},
		{
			name:      "顿号分隔",
			input:     "a.com、b.com、c.com",
			options:   bulkOptions,
			wantTotal: 3,
			wantTargets: []BulkTarget{
				{Host: "a.com", Port: 443, Name: "a.com"},
				{Host: "b.com", Port: 443, Name: "b.com"},
				{Host: "c.com", Port: 443, Name: "c.com"},
			},
		},
		{
			name:      "支持 host:port 形式",
			input:     "example.com:8443\n[::1]:9443",
			options:   bulkOptions,
			wantTotal: 2,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 8443, Name: "example.com"},
				{Host: "::1", Port: 9443, Name: "::1"},
			},
		},
		{
			name:      "支持 名称=域名 形式",
			input:     "官网=example.com",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "官网"},
			},
		},
		{
			name:      "支持 名称=目标 且目标带端口",
			input:     "官网=example.com:8443",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 8443, Name: "官网"},
			},
		},
		{
			name:      "大小写与结尾点会被归一化",
			input:     "EXAMPLE.com.\n",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
			},
		},
		{
			name:      "重复项会被识别且只保留一份",
			input:     "example.com\nexample.com:443\nEXAMPLE.COM",
			options:   bulkOptions,
			wantTotal: 3,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
			},
			wantDuplicate: []string{"example.com:443", "EXAMPLE.COM"},
		},
		{
			name:      "不同端口视为不同目标",
			input:     "example.com\nexample.com:8443",
			options:   bulkOptions,
			wantTotal: 2,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
				{Host: "example.com", Port: 8443, Name: "example.com"},
			},
		},
		{
			name:      "注释行被忽略",
			input:     "# 备注\n// 另一条备注\nexample.com",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
			},
		},
		{
			name:      "非法条目被单独报出且不影响其它条目",
			input:     "example.com\n坏域名!\nexample.org:99999",
			options:   bulkOptions,
			wantTotal: 3,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
			},
			wantInvalid: []BulkInvalid{
				{Input: "坏域名!", Reason: invalidReason},
				{Input: "example.org:99999", Reason: "端口号超出范围（1-65535）：99999"},
			},
		},
		{
			name:      "含空格的片段会被拆成多个条目分别报出",
			input:     "坏 域名!",
			options:   bulkOptions,
			wantTotal: 2,
			wantInvalid: []BulkInvalid{
				{Input: "坏", Reason: invalidReason},
				{Input: "域名!", Reason: invalidReason},
			},
		},
		{
			name:      "空输入返回空结果",
			input:     "   \n\n  ",
			options:   bulkOptions,
			wantTotal: 0,
		},
		{
			name: "超过上限时截断并标记",
			input: strings.Join([]string{
				"host0.com", "host1.com", "host2.com", "host3.com", "host4.com",
				"host5.com", "host6.com", "host7.com", "host8.com", "host9.com",
			}, "\n"),
			options:       ParseOptions{DefaultPort: 443, MaxEntries: 5},
			wantTotal:     5,
			wantTruncated: true,
			wantTargets: []BulkTarget{
				{Host: "host0.com", Port: 443, Name: "host0.com"},
				{Host: "host1.com", Port: 443, Name: "host1.com"},
				{Host: "host2.com", Port: 443, Name: "host2.com"},
				{Host: "host3.com", Port: 443, Name: "host3.com"},
				{Host: "host4.com", Port: 443, Name: "host4.com"},
			},
		},
		{
			name:      "支持完整网址，协议与结尾斜杠被忽略",
			input:     "https://lexusfuwuche.epwang.com.cn/ https://lexusdaibuche.epwang.com.cn/",
			options:   bulkOptions,
			wantTotal: 2,
			wantTargets: []BulkTarget{
				{Host: "lexusfuwuche.epwang.com.cn", Port: 443, Name: "lexusfuwuche.epwang.com.cn"},
				{Host: "lexusdaibuche.epwang.com.cn", Port: 443, Name: "lexusdaibuche.epwang.com.cn"},
			},
		},
		{
			name:      "网址里的端口优先于默认端口",
			input:     "https://example.com:8443/",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 8443, Name: "example.com"},
			},
		},
		{
			name:      "网址的路径、查询串与片段被忽略",
			input:     "https://example.com/a/b?x=1&y=2#top\nhttp://example.org/page",
			options:   bulkOptions,
			wantTotal: 2,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
				{Host: "example.org", Port: 443, Name: "example.org"},
			},
		},
		{
			name:      "协议相对地址被接受",
			input:     "//example.com",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
			},
		},
		{
			name:      "不支持的协议会被拒绝并说明原因",
			input:     "ftp://example.com",
			options:   bulkOptions,
			wantTotal: 1,
			wantInvalid: []BulkInvalid{
				{Input: "ftp://example.com", Reason: "只支持 http/https 协议（当前为 ftp://）"},
			},
		},
		{
			name:      "支持 名称=网址 形式",
			input:     "官网=https://example.com/",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "官网"},
			},
		},
		{
			name:      "网址查询串里的等号不会被误当成名称分隔符",
			input:     "https://example.com/?a=b",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
			},
		},
		{
			name:      "带结尾斜杠的裸域名也能解析",
			input:     "example.com/",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
			},
		},
		{
			name:      "网址缺少主机名时给出明确原因",
			input:     "https://",
			options:   bulkOptions,
			wantTotal: 1,
			wantInvalid: []BulkInvalid{
				{Input: "https://", Reason: "网址缺少主机名"},
			},
		},
		{
			name:      "端口不是数字时说明具体内容",
			input:     "example.com:abc",
			options:   bulkOptions,
			wantTotal: 1,
			wantInvalid: []BulkInvalid{
				{Input: "example.com:abc", Reason: "端口号不合法：abc，应为 1-65535 的数字"},
			},
		},
		{
			name:      "端口为空时说明具体内容",
			input:     "example.com:",
			options:   bulkOptions,
			wantTotal: 1,
			wantInvalid: []BulkInvalid{
				{Input: "example.com:", Reason: "端口号不合法：（空），应为 1-65535 的数字"},
			},
		},
		{
			name:      "行内注释会被忽略",
			input:     "example.com # 这是备注\nexample.org // 另一条",
			options:   bulkOptions,
			wantTotal: 2,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
				{Host: "example.org", Port: 443, Name: "example.org"},
			},
		},
		{
			name:      "IPv6 字面量不带端口时用默认端口",
			input:     "[::1]",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "::1", Port: 443, Name: "::1"},
			},
		},
		{
			name:      "带 zone ID 的 IPv6 裸地址按 IPv6 处理",
			input:     "fe80::1%eth0",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "fe80::1%eth0", Port: 443, Name: "fe80::1%eth0"},
			},
		},
		{
			name:      "IPv6 字面量缺少右括号",
			input:     "[::1",
			options:   bulkOptions,
			wantTotal: 1,
			wantInvalid: []BulkInvalid{
				{Input: "[::1", Reason: "IPv6 地址缺少右括号"},
			},
		},
		{
			name:      "IPv6 字面量后存在多余内容",
			input:     "[::1]abc",
			options:   bulkOptions,
			wantTotal: 1,
			wantInvalid: []BulkInvalid{
				{Input: "[::1]abc", Reason: "IPv6 地址后存在多余内容"},
			},
		},
		{
			name:      "默认名称会覆盖 host 名称",
			input:     "example.com",
			options:   ParseOptions{DefaultPort: 443, DefaultName: "站点"},
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "站点"},
			},
		},
		{
			name:      "名称里带斜杠时整串按目标解析",
			input:     "a/b=example.com",
			options:   bulkOptions,
			wantTotal: 1,
			wantTargets: []BulkTarget{
				{Host: "a", Port: 443, Name: "a"},
			},
		},
		{
			name:      "Windows 换行符也能切分",
			input:     "example.com\r\nexample.org\rexample.net",
			options:   bulkOptions,
			wantTotal: 3,
			wantTargets: []BulkTarget{
				{Host: "example.com", Port: 443, Name: "example.com"},
				{Host: "example.org", Port: 443, Name: "example.org"},
				{Host: "example.net", Port: 443, Name: "example.net"},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := ParseBulkInput(test.input, test.options)

			if result.Total != test.wantTotal {
				t.Errorf("Total = %d, want %d", result.Total, test.wantTotal)
			}
			if result.Truncated != test.wantTruncated {
				t.Errorf("Truncated = %v, want %v", result.Truncated, test.wantTruncated)
			}
			if !equalTargets(result.Targets, test.wantTargets) {
				t.Errorf("Targets = %+v, want %+v", result.Targets, test.wantTargets)
			}
			if !equalStrings(result.Duplicates, test.wantDuplicate) {
				t.Errorf("Duplicates = %+v, want %+v", result.Duplicates, test.wantDuplicate)
			}
			if !equalInvalid(result.Invalid, test.wantInvalid) {
				t.Errorf("Invalid = %+v, want %+v", result.Invalid, test.wantInvalid)
			}
		})
	}
}

func TestIsValidHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{host: "example.com", want: true},
		{host: "localhost", want: true},
		{host: "192.168.1.1", want: true},
		{host: "::1", want: true},
		{host: "bad host.com", want: false},
		{host: "-lead.com", want: false},
		{host: "", want: false},
		// 追加用例
		{host: "trail-.com", want: false},
		{host: "a..b", want: false},
		{host: "example.com.", want: false},
		{host: "_underscore.example.com", want: true},
		{host: "a" + strings.Repeat("b", 63) + ".com", want: false},
		{host: "a" + strings.Repeat("b", 62) + ".com", want: true},
		{host: strings.Repeat("a", 254), want: false},
		// IPv6 的 zone ID 与 Node 的 net.isIP 保持一致
		{host: "fe80::1%eth0", want: true},
		{host: "::1%8443", want: true},
		{host: "::1%a_b", want: false},
		{host: "010.1.1.1", want: true},
		{host: "example.com:8443", want: false},
	}

	for _, test := range tests {
		t.Run(test.host, func(t *testing.T) {
			if got := IsValidHost(test.host); got != test.want {
				t.Errorf("IsValidHost(%q) = %v, want %v", test.host, got, test.want)
			}
		})
	}
}

func TestStripComment(t *testing.T) {
	tests := []struct {
		line string
		want string
	}{
		// TS 用例
		{line: "# 整行注释", want: ""},
		{line: "// 整行注释", want: ""},
		{line: "example.com # 行内备注", want: "example.com "},
		{line: "example.com // 行内备注", want: "example.com "},
		{line: "https://example.com/a#top", want: "https://example.com/a#top"},
		{line: "//example.com", want: "//example.com"},
		// 追加用例
		{line: "#", want: ""},
		{line: "a#b", want: "a#b"},
		{line: "example.com #", want: "example.com "},
		{line: "example.com #备注", want: "example.com "},
		{line: "https://example.com", want: "https://example.com"},
		{line: "example.com//path", want: "example.com//path"},
		{line: "example.com /path", want: "example.com /path"},
	}

	for _, test := range tests {
		t.Run(test.line, func(t *testing.T) {
			if got := StripComment(test.line); got != test.want {
				t.Errorf("StripComment(%q) = %q, want %q", test.line, got, test.want)
			}
		})
	}
}

// TestBulkParseResultJSON 固定 JSON 输出：字段顺序与空切片都要和 TS 版一致。
func TestBulkParseResultJSON(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "空结果序列化成空数组",
			input: "",
			want:  `{"total":0,"targets":[],"duplicates":[],"invalid":[],"truncated":false}`,
		},
		{
			name:  "含目标与非法条目",
			input: "example.com\n坏域名!",
			want:  `{"total":2,"targets":[{"host":"example.com","port":443,"name":"example.com"}],"duplicates":[],"invalid":[{"input":"坏域名!","reason":"域名格式不合法：只允许字母、数字、点、横线与下划线"}],"truncated":false}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data, err := json.Marshal(ParseBulkInput(test.input, bulkOptions))
			if err != nil {
				t.Fatalf("json.Marshal() error = %v", err)
			}
			if string(data) != test.want {
				t.Errorf("json = %s, want %s", data, test.want)
			}
		})
	}
}
