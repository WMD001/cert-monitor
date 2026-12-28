// Package lib 放与业务无关的纯函数工具：网络地址判定、时间格式化、
// 批量文本解析、Prometheus 指标渲染与历史数据保留策略。
package lib

import "net"

// IsPrivateAddress 判断地址是否属于内网/保留网段。
//
// 监控器本质是主动连接任意地址，开放给外部用户时必须拦截私网与元数据地址，
// 否则就等于提供了一个内网代理扫描器。
//
// 非 IP 字面量（域名）一律返回 false，由上层自行解析后再判断。
func IsPrivateAddress(address string) bool {
	ip := net.ParseIP(address)
	if ip == nil {
		return false
	}

	// IPv4 与 IPv4-mapped（::ffff:a.b.c.d）都走 IPv4 规则。
	if v4 := ip.To4(); v4 != nil {
		return isPrivateIPv4(v4)
	}

	v6 := ip.To16()
	if v6 == nil {
		return false
	}

	// 内嵌 IPv4 的写法按 IPv4 规则判断。
	if embedded := embeddedIPv4(v6); embedded != nil {
		return isPrivateIPv4(embedded)
	}

	first := v6[0]

	// fe80::/10 链路本地
	if first&0xfc == 0xfe {
		return true
	}
	// fc00::/7 唯一本地地址
	if first&0xfe == 0xfc {
		return true
	}
	// fec0::/10 站点本地地址（已废弃但仍可能在内网出现）
	if first&0xfc == 0xfe && v6[1] == 0xc0 {
		return true
	}

	return false
}

// isPrivateIPv4 判断 IPv4 是否落在私网与保留网段内。
func isPrivateIPv4(ip net.IP) bool {
	if len(ip) != 4 {
		return false
	}
	a, b := int(ip[0]), int(ip[1])
	switch {
	case a == 10, a == 127, a == 0:
		return true
	case a == 172 && b >= 16 && b <= 31:
		return true
	case a == 192 && b == 168:
		return true
	case a == 169 && b == 254:
		return true
	case a == 100 && b >= 64 && b <= 127:
		return true
	case a >= 224:
		return true
	}
	return false
}

// embeddedIPv4 取出 IPv6 地址里内嵌的 IPv4。
//
// 覆盖三类写法：
//   - IPv4-mapped   ::ffff:169.254.169.254
//   - IPv4-compatible（已废弃）::169.254.169.254
//   - NAT64         64:ff9b::169.254.169.254
//
// 这类地址本质上就是一个 IPv4，只是套了个 IPv6 的壳，
// 只看 IPv6 的前缀会把它当成公网地址放过去——云元数据端点就是这么绕进来的。
func embeddedIPv4(ip net.IP) net.IP {
	if len(ip) != 16 {
		return nil
	}

	mapped := allZero(ip[0:10]) && ip[10] == 0xff && ip[11] == 0xff
	compatible := allZero(ip[0:12])
	nat64 := ip[0] == 0x00 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b && allZero(ip[4:12])

	if !mapped && !compatible && !nat64 {
		return nil
	}
	return net.IPv4(ip[12], ip[13], ip[14], ip[15]).To4()
}

// allZero 判断切片是否全为 0。
func allZero(b []byte) bool {
	for _, value := range b {
		if value != 0 {
			return false
		}
	}
	return true
}
