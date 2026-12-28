package lib

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// BulkTarget 解析出的单个监控目标。
type BulkTarget struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	Name string `json:"name"`
}

// BulkInvalid 无法解析的条目及原因。
type BulkInvalid struct {
	Input  string `json:"input"`
	Reason string `json:"reason"`
}

// BulkParseResult 批量导入的解析结果。
//
// 三个切片必须是非 nil 的空切片：前端直接消费这份 JSON，
// 序列化成 null 会让前端判空逻辑出错。
type BulkParseResult struct {
	// Total 有效条目数（含被判定为重复的）
	Total int `json:"total"`
	// Targets 去重后可直接导入的目标
	Targets []BulkTarget `json:"targets"`
	// Duplicates 与前面重复而被跳过的原始文本
	Duplicates []string `json:"duplicates"`
	// Invalid 格式非法的条目
	Invalid []BulkInvalid `json:"invalid"`
	// Truncated 是否因为超过上限被截断
	Truncated bool `json:"truncated"`
}

// ParseOptions 批量导入的解析选项。
type ParseOptions struct {
	// DefaultPort 未显式指定端口时使用的默认端口
	DefaultPort int
	// DefaultName 默认名称前缀；为空时用 host 本身作为名称
	DefaultName string
	// MaxEntries 单次导入上限，防止误粘贴超大文件；0 表示使用默认上限
	MaxEntries int
}

// defaultMaxEntries 单次导入的默认条目上限。
const defaultMaxEntries = 500

// schemePattern 协议前缀：形如 `https://`、`ftp://`。
var schemePattern = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*)://`)

// hostPattern 主机名允许出现的字符：字母、数字、点、横线与下划线。
var hostPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// 下面两个正则照抄 Node 的 net.isIP 实现（lib/internal/net.js）：
//
// Node 用正则判定 IP，并且允许 IPv6 带 RFC 4007 的 zone ID（如 `fe80::1%eth0`）。
// Go 的 net.ParseIP 不认 zone，net/netip 又在部分写法上与 Node 不一致
// （比如带 zone 的 IPv4-mapped 地址），照抄正则才能与 TS 版逐字节对齐。
const (
	nodeV4Seg = `(?:25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])`
	nodeV4Str = `(?:` + nodeV4Seg + `\.){3}` + nodeV4Seg
	nodeV6Seg = `(?:[0-9a-fA-F]{1,4})`
)

var (
	nodeIPv4Pattern = regexp.MustCompile(`^` + nodeV4Str + `$`)
	nodeIPv6Pattern = regexp.MustCompile(`^(?:` +
		`(?:` + nodeV6Seg + `:){7}(?:` + nodeV6Seg + `|:)|` +
		`(?:` + nodeV6Seg + `:){6}(?:` + nodeV4Str + `|:` + nodeV6Seg + `|:)|` +
		`(?:` + nodeV6Seg + `:){5}(?::` + nodeV4Str + `|(?::` + nodeV6Seg + `){1,2}|:)|` +
		`(?:` + nodeV6Seg + `:){4}(?:(?::` + nodeV6Seg + `){0,1}:` + nodeV4Str + `|(?::` + nodeV6Seg + `){1,3}|:)|` +
		`(?:` + nodeV6Seg + `:){3}(?:(?::` + nodeV6Seg + `){0,2}:` + nodeV4Str + `|(?::` + nodeV6Seg + `){1,4}|:)|` +
		`(?:` + nodeV6Seg + `:){2}(?:(?::` + nodeV6Seg + `){0,3}:` + nodeV4Str + `|(?::` + nodeV6Seg + `){1,5}|:)|` +
		`(?:` + nodeV6Seg + `:){1}(?:(?::` + nodeV6Seg + `){0,4}:` + nodeV4Str + `|(?::` + nodeV6Seg + `){1,6}|:)|` +
		`(?::(?:(?::` + nodeV6Seg + `){0,5}:` + nodeV4Str + `|(?::` + nodeV6Seg + `){1,7}|:))` +
		`)(?:%[0-9A-Za-z.:-]{1,})?$`)
)

// isIPAddress 判断字符串是否为合法 IP 字面量，语义与 Node 的 net.isIP 一致。
func isIPAddress(host string) bool {
	return nodeIPv4Pattern.MatchString(host) || nodeIPv6Pattern.MatchString(host)
}

// IsValidHost 判断主机名是否合法。支持 IP、单段内网主机名与多级域名。
func IsValidHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	// 合法 IP 直接放行，IPv4 与 IPv6 都算。
	if isIPAddress(host) {
		return true
	}
	if !hostPattern.MatchString(host) {
		return false
	}

	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
	}
	return true
}

// StripComment 去掉行内注释。
//
// 规则：
//   - `#` 出现在行首或空白之后 → 从这里开始是注释
//   - `#` 紧跟在其它字符后面 → 是 URL 的片段标识符（如 `a.com/p#top`），保留
//   - `//` 出现在行首且后面跟着空白 → 整行注释
//   - `//` 出现在空白之后 → 从这里开始是注释
//   - `://` → 协议前缀，不是注释
//   - 行首的 `//example.com` → 协议相对地址，不是注释
func StripComment(line string) string {
	runes := []rune(line)

	for index := 0; index < len(runes); index++ {
		char := runes[index]

		if char == '#' {
			if index == 0 || isSpace(runes[index-1]) {
				return string(runes[:index])
			}
			// 紧跟其它字符的 # 是 URL 片段，保留。
			continue
		}

		if char == '/' && index+1 < len(runes) && runes[index+1] == '/' {
			if index == 0 {
				// 行首的 // 后面跟空白才是注释，否则是协议相对地址
				if index+2 >= len(runes) || isSpace(runes[index+2]) {
					return ""
				}
				continue
			}
			if isSpace(runes[index-1]) {
				return string(runes[:index])
			}
			// 前一个字符是冒号时是协议前缀，不是注释。
			continue
		}
	}

	return line
}

// ParseBulkInput 解析批量导入文本。
//
// 支持的写法：
//   - `example.com`                      域名，端口取默认值，名称取域名
//   - `example.com:8443`                 指定端口
//   - `[::1]:8443`                       IPv6 字面量加端口
//   - `https://example.com/`             完整网址，协议、路径与结尾斜杠会被忽略
//   - `https://example.com:8443/path`    完整网址带端口
//   - `//example.com`                    协议相对地址
//   - `官网=example.com`                 显式指定名称（用等号分隔，避免与逗号分隔冲突）
//   - `example.com:8443  官网`           同一行可用空格或逗号放多个条目
//   - `# 注释` 或 `// 注释`              注释行会被忽略，行内 `#` 之后的内容也会被忽略
func ParseBulkInput(text string, options ParseOptions) BulkParseResult {
	result := BulkParseResult{
		Targets:    []BulkTarget{},
		Duplicates: []string{},
		Invalid:    []BulkInvalid{},
	}

	maxEntries := options.MaxEntries
	if maxEntries == 0 {
		maxEntries = defaultMaxEntries
	}

	seen := make(map[string]bool)
	total := 0
	truncated := false

	for _, rawLine := range splitLines(text) {
		line := strings.TrimSpace(StripComment(rawLine))
		if line == "" {
			continue
		}

		for _, token := range splitEntries(line) {
			entry := strings.TrimSpace(token)
			if entry == "" {
				continue
			}

			if total >= maxEntries {
				truncated = true
				break
			}
			total++

			// 名称：名称=目标
			name := options.DefaultName
			rest := entry
			if equals := strings.Index(entry, "="); equals > 0 {
				candidate := strings.TrimSpace(entry[:equals])
				// 名称里不允许出现协议、斜杠与冒号，
				// 否则 `https://a.com/?x=y` 里的查询串会被误当成名称
				if candidate != "" && !strings.ContainsAny(candidate, ":/") {
					name = candidate
					rest = strings.TrimSpace(entry[equals+1:])
				}
			}

			host, port, reason := parseEntry(rest, options.DefaultPort)
			if reason != "" {
				result.Invalid = append(result.Invalid, BulkInvalid{Input: entry, Reason: reason})
				continue
			}

			key := host + ":" + strconv.Itoa(port)
			if seen[key] {
				result.Duplicates = append(result.Duplicates, entry)
				continue
			}
			seen[key] = true

			if name == "" {
				name = host
			}
			result.Targets = append(result.Targets, BulkTarget{Host: host, Port: port, Name: name})
		}

		if truncated {
			break
		}
	}

	result.Total = total
	result.Truncated = truncated
	return result
}

// parseEntry 解析单个条目的主机与端口。
//
// 支持的写法：
//   - `example.com`                      域名，端口取默认值
//   - `example.com:8443`                 指定端口
//   - `[::1]:8443`                       IPv6 字面量加端口
//   - `https://example.com/`             完整网址，协议、路径与结尾斜杠都会被忽略
//   - `https://example.com:8443/path`    完整网址带端口
//   - `//example.com`                    协议相对地址
//
// 端口的取法：条目里写了端口就以条目为准，否则用导入时设置的默认端口。
// 协议只用来校验，不参与端口推断——本工具监控的是 HTTPS。
//
// 第三个返回值是空串表示解析成功，否则是失败原因。
func parseEntry(entry string, defaultPort int) (string, int, string) {
	value := entry

	if match := schemePattern.FindStringSubmatch(value); match != nil {
		name := strings.ToLower(match[1])
		if name != "http" && name != "https" {
			return "", 0, "只支持 http/https 协议（当前为 " + name + "://）"
		}
		value = value[len(match[0]):]
	} else if strings.HasPrefix(value, "//") {
		value = value[2:]
	}

	// 路径、查询串与片段只保留主机与端口
	if cut := strings.IndexAny(value, "/?#"); cut >= 0 {
		value = value[:cut]
	}

	host := ""
	port := defaultPort

	if strings.HasPrefix(value, "[") {
		// IPv6 字面量：[::1] 或 [::1]:8443
		closeIndex := strings.Index(value, "]")
		if closeIndex < 0 {
			return "", 0, "IPv6 地址缺少右括号"
		}
		host = value[1:closeIndex]
		tail := value[closeIndex+1:]
		if strings.HasPrefix(tail, ":") {
			raw := tail[1:]
			parsed, ok := parsePort(raw)
			if !ok {
				return "", 0, portReason(raw)
			}
			port = parsed
		} else if tail != "" {
			return "", 0, "IPv6 地址后存在多余内容"
		}
	} else {
		first := strings.Index(value, ":")
		last := strings.LastIndex(value, ":")
		if first >= 0 && first == last {
			raw := value[last+1:]
			parsed, ok := parsePort(raw)
			if !ok {
				return "", 0, portReason(raw)
			}
			host = value[:last]
			port = parsed
		} else {
			// 出现多个冒号时按裸 IPv6 处理
			host = value
		}
	}

	host = strings.ToLower(strings.TrimSuffix(host, "."))

	if host == "" {
		return "", 0, "网址缺少主机名"
	}
	if !IsValidHost(host) {
		return "", 0, "域名格式不合法：只允许字母、数字、点、横线与下划线"
	}

	return host, port, ""
}

// parsePort 解析端口号，只接受 1-65535 的十进制数字。
func parsePort(value string) (int, bool) {
	if len(value) == 0 || len(value) > 5 {
		return 0, false
	}
	for index := 0; index < len(value); index++ {
		if value[index] < '0' || value[index] > '9' {
			return 0, false
		}
	}

	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return 0, false
	}
	return port, true
}

// portReason 端口不合法时的具体原因。
func portReason(raw string) string {
	if isAllDigits(raw) {
		return "端口号超出范围（1-65535）：" + raw
	}
	if raw == "" {
		return "端口号不合法：（空），应为 1-65535 的数字"
	}
	return "端口号不合法：" + raw + "，应为 1-65535 的数字"
}

// isAllDigits 判断字符串是否全部由 ASCII 数字组成（空串不算）。
func isAllDigits(value string) bool {
	if value == "" {
		return false
	}
	for index := 0; index < len(value); index++ {
		if value[index] < '0' || value[index] > '9' {
			return false
		}
	}
	return true
}

// splitLines 按 `\r\n`、`\r`、`\n` 切分文本。
func splitLines(text string) []string {
	lines := make([]string, 0, strings.Count(text, "\n")+1)
	start := 0

	for index := 0; index < len(text); index++ {
		switch text[index] {
		case '\r':
			lines = append(lines, text[start:index])
			if index+1 < len(text) && text[index+1] == '\n' {
				index++ // \r\n 算一个分隔符
			}
			start = index + 1
		case '\n':
			lines = append(lines, text[start:index])
			start = index + 1
		}
	}

	return append(lines, text[start:])
}

// splitEntries 按分隔符切分一行内的条目。
//
// 分隔符是任意空白与 `,` `，` `;` `；` `、` 的连续组合，
// 一行内出现多个分隔符时视为多个条目。
func splitEntries(line string) []string {
	runes := []rune(line)
	tokens := make([]string, 0, 4)
	start := 0

	for index, char := range runes {
		if !isSeparator(char) {
			continue
		}
		if index > start {
			tokens = append(tokens, string(runes[start:index]))
		}
		start = index + 1
	}
	if start < len(runes) {
		tokens = append(tokens, string(runes[start:]))
	}

	return tokens
}

// isSeparator 判断字符是否为条目分隔符。
func isSeparator(char rune) bool {
	switch char {
	case ',', '，', ';', '；', '、':
		return true
	}
	return isSpace(char)
}

// isSpace 判断字符是否为空白字符。
//
// JS 的 `\s` 覆盖 ASCII 空白与 Unicode 空白类别，
// 而 Go 的 regexp `\s` 只有 `[\t\n\f\r ]`，这里统一用 unicode.IsSpace。
func isSpace(char rune) bool {
	return unicode.IsSpace(char)
}
