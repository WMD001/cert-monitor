// Package collector 负责与目标站点建立 TLS 握手，并把服务端证书转换成监控快照。
package collector

import (
	"context"
	"crypto/dsa"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/domain"
	"github.com/WMD001/cert-monitor/server/internal/lib"
)

// Target 一次采集的目标。
type Target struct {
	// Host 监控目标主机名，必填
	Host string
	// Port 监控目标端口，必填
	Port int
	// SNI 握手用的服务器名，空字符串表示取 Host
	SNI string
	// ResolveIP 指定解析用的 IP（内网证书或 SNI 路由场景），空字符串表示用 Host
	ResolveIP string
	// AllowPrivate 是否允许连接内网地址，nil 表示用全局配置
	AllowPrivate *bool
}

// Result 一次采集的结果。
type Result struct {
	// OK 握手是否成功
	OK bool
	// Snapshot 握手成功时的证书快照
	Snapshot *domain.CertificateSnapshot
	// Error 握手失败时的错误描述
	Error string
}

// CollectCertificate 建立一次 TLS 握手并抓取服务端证书链。
//
// defaultAllowPrivate 是全局的 mon_allow_private_targets 配置，
// target.AllowPrivate 非 nil 时以它为准。
func CollectCertificate(target Target, timeoutMs int, defaultAllowPrivate bool) Result {
	allowPrivate := defaultAllowPrivate
	if target.AllowPrivate != nil {
		allowPrivate = *target.AllowPrivate
	}

	servername := target.SNI
	if servername == "" {
		servername = target.Host
	}

	raw := target.ResolveIP
	if raw == "" {
		raw = target.Host
	}

	addresses, errText := resolveConnectAddresses(raw, allowPrivate)
	if errText != "" {
		return Result{OK: false, Error: errText}
	}

	lastError := fmt.Sprintf("无法连接 %s:%d", target.Host, target.Port)
	for _, address := range addresses {
		result := connectOnce(address, target, servername, timeoutMs)
		if result.OK {
			return result
		}
		lastError = result.Error
	}
	return Result{OK: false, Error: lastError}
}

// resolveConnectAddresses 决定实际要连接的地址。
//
// 允许内网时保持原样（交给系统解析），行为不变。
// 禁止内网时先自己解析域名，逐个检查解析结果，
// 解析到内网地址就拒绝连接——这是防内网代理扫描的关键一步，
// 只在创建监控项时检查 host 字段是不够的，域名随时可能解析到内网。
func resolveConnectAddresses(raw string, allowPrivate bool) ([]string, string) {
	if allowPrivate {
		return []string{raw}, ""
	}

	if net.ParseIP(raw) != nil {
		if lib.IsPrivateAddress(raw) {
			return nil, fmt.Sprintf("目标 %s 是内网地址，当前配置禁止监控内网地址", raw)
		}
		return []string{raw}, ""
	}

	resolved, err := net.DefaultResolver.LookupIPAddr(context.Background(), raw)
	if err != nil {
		return nil, fmt.Sprintf("域名 %s 解析失败：%s", raw, err.Error())
	}
	if len(resolved) == 0 {
		return nil, fmt.Sprintf("域名 %s 没有解析到任何地址", raw)
	}

	allowed := make([]net.IPAddr, 0, len(resolved))
	for _, item := range resolved {
		if !lib.IsPrivateAddress(item.IP.String()) {
			allowed = append(allowed, item)
		}
	}
	if len(allowed) == 0 {
		list := make([]string, 0, len(resolved))
		for _, item := range resolved {
			list = append(list, item.IP.String())
		}
		return nil, fmt.Sprintf("域名 %s 解析到内网地址（%s），当前配置禁止监控内网地址", raw, strings.Join(list, "、"))
	}

	// IPv4 优先，IPv6 作为备选
	sort.SliceStable(allowed, func(i, j int) bool {
		return ipFamily(allowed[i]) < ipFamily(allowed[j])
	})

	addresses := make([]string, 0, len(allowed))
	for _, item := range allowed {
		addresses = append(addresses, item.IP.String())
	}
	return addresses, ""
}

// ipFamily 返回地址族，IPv4 是 4，IPv6 是 6。
func ipFamily(addr net.IPAddr) int {
	if addr.IP.To4() != nil {
		return 4
	}
	return 6
}

// connectOnce 对单个地址建立一次握手。
func connectOnce(address string, target Target, servername string, timeoutMs int) Result {
	timeout := time.Duration(timeoutMs) * time.Millisecond
	addressPort := net.JoinHostPort(address, strconv.Itoa(target.Port))

	var conn net.Conn
	var err error
	if timeout > 0 {
		conn, err = net.DialTimeout("tcp", addressPort, timeout)
	} else {
		conn, err = net.Dial("tcp", addressPort)
	}
	if err != nil {
		if isTimeoutError(err) {
			return Result{OK: false, Error: timeoutMessage(timeoutMs)}
		}
		return Result{OK: false, Error: err.Error()}
	}
	defer conn.Close()

	// 握手也要受同一个超时约束。
	if timeout > 0 {
		if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
			return Result{OK: false, Error: err.Error()}
		}
	}

	config := &tls.Config{
		// 关键：这里必须跳过标准校验。
		// 证书过期 / 不受信时标准校验会让握手直接失败，反而拿不到证书内容，
		// 就无法区分「已过期」「链不受信」「域名不匹配」这些不同结论。
		// 校验改由本地在 verifyChain 中完成。
		InsecureSkipVerify: true,
	}
	// SNI 不能是 IP 字面量，否则部分服务端会直接中断握手。
	if servername != "" && net.ParseIP(servername) == nil {
		config.ServerName = servername
	}

	tlsConn := tls.Client(conn, config)
	if err := tlsConn.Handshake(); err != nil {
		if isTimeoutError(err) {
			return Result{OK: false, Error: timeoutMessage(timeoutMs)}
		}
		return Result{OK: false, Error: err.Error()}
	}
	defer tlsConn.Close()

	state := tlsConn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return Result{OK: false, Error: "TLS 握手成功但未返回对端证书"}
	}

	leaf := state.PeerCertificates[0]
	hostname := servername
	if hostname == "" {
		hostname = target.Host
	}

	return Result{OK: true, Snapshot: buildSnapshot(state, leaf, state.PeerCertificates, hostname)}
}

// buildSnapshot 把握手结果整理成证书快照。
func buildSnapshot(state tls.ConnectionState, leaf *x509.Certificate, chain []*x509.Certificate, hostname string) *domain.CertificateSnapshot {
	return &domain.CertificateSnapshot{
		Subject:            formatName(leaf.Subject),
		SubjectAltName:     formatSubjectAltName(leaf),
		Issuer:             formatName(leaf.Issuer),
		SerialNumber:       formatSerialNumber(leaf.SerialNumber),
		ValidFrom:          formatTime(leaf.NotBefore),
		ValidTo:            formatTime(leaf.NotAfter),
		ExpiresAt:          formatTime(leaf.NotAfter),
		Fingerprint256:     fingerprint256(leaf),
		KeyAlgorithm:       keyAlgorithm(leaf.PublicKey),
		KeySize:            keySize(leaf.PublicKey),
		SignatureAlgorithm: ExtractSignatureAlgorithm(leaf.Raw),
		Protocol:           protocolName(state.Version),
		Cipher:             cipherName(state.CipherSuite),
		Chain:              verifyChain(chain, hostname),
	}
}

// verifyChain 校验证书链并给出信任结论。
//
// 与 Node 版的一个关键差别：Node 会用本地信任库补齐签发者，
// Go 不会，所以这里只用服务端发来的链做中间证书，不自行补根。
func verifyChain(chain []*x509.Certificate, hostname string) domain.ChainInfo {
	info := domain.ChainInfo{
		Subjects: []string{},
		Issuers:  []string{},
		Errors:   []string{},
	}

	if len(chain) == 0 {
		info.Errors = append(info.Errors, "未获取到证书链")
		return info
	}

	leaf := chain[0]
	info.SelfSigned = isSelfSigned(leaf)

	path, trusted := verifyTrust(chain)
	if trusted {
		info.Trusted = true
	} else if info.SelfSigned {
		info.Errors = append(info.Errors, "证书为自签名证书，不受系统信任库认可")
	} else {
		info.Errors = append(info.Errors, "证书链无法回溯到系统受信任的根证书")
	}

	if err := leaf.VerifyHostname(hostname); err != nil {
		info.HostnameMatches = false
		info.Errors = append(info.Errors, fmt.Sprintf("证书未覆盖监控域名 %s", hostname))
	} else {
		info.HostnameMatches = true
	}

	for _, cert := range path {
		info.Subjects = append(info.Subjects, formatName(cert.Subject))
		info.Issuers = append(info.Issuers, formatName(cert.Issuer))
	}
	info.Length = len(path)

	return info
}

// verifyTrust 用系统根证书库判定链是否可信，并返回展示用的证书路径。
//
// CurrentTime 先取当前时间；如果失败原因是证书已过期，
// 改用叶子证书有效期内的时刻重试，避免把「已过期」误判成「链不受信」。
func verifyTrust(chain []*x509.Certificate) ([]*x509.Certificate, bool) {
	leaf := chain[0]

	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		roots = x509.NewCertPool()
	}
	intermediates := x509.NewCertPool()
	for _, cert := range chain[1:] {
		intermediates.AddCert(cert)
	}

	attempts := []time.Time{
		time.Now(),
		leaf.NotBefore.Add(time.Minute),
		leaf.NotAfter.Add(-time.Minute),
	}
	for index, currentTime := range attempts {
		chains, err := leaf.Verify(x509.VerifyOptions{
			Roots:         roots,
			Intermediates: intermediates,
			KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
			CurrentTime:   currentTime,
		})
		if err == nil && len(chains) > 0 {
			return chains[0], true
		}
		// 只有因为过期失败时才换时间重试，其它原因重试没有意义。
		if !isExpiredError(err) {
			break
		}
		if index == len(attempts)-1 {
			break
		}
	}

	// 验证不通过时展示服务端发来的链（叶子在前）。
	return chain, false
}

// isExpiredError 判断错误是否由证书过期引起。
func isExpiredError(err error) bool {
	var invalid x509.CertificateInvalidError
	if errors.As(err, &invalid) {
		return invalid.Reason == x509.Expired
	}
	return false
}

// isSelfSigned 判断叶子证书是否自签名。
//
// 判定条件与 Node 版一致：主体与颁发者相同，且能用自身公钥验证自己的签名。
func isSelfSigned(leaf *x509.Certificate) bool {
	if leaf.Subject.String() != leaf.Issuer.String() {
		return false
	}
	return leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil
}

// attributeTypeNames 常见的属性类型 OID 与短名对照。
var attributeTypeNames = map[string]string{
	"2.5.4.6":  "C",
	"2.5.4.10": "O",
	"2.5.4.11": "OU",
	"2.5.4.3":  "CN",
	"2.5.4.5":  "SERIALNUMBER",
	"2.5.4.7":  "L",
	"2.5.4.8":  "ST",
	"2.5.4.9":  "STREET",
	"2.5.4.17": "POSTALCODE",
}

// formatName 把证书里的名字渲染成 Node 的 "CN=example.com, O=Org" 形式。
//
// Go 自带的 pkix.Name.String() 用逗号且不带空格，属性顺序也和 Node 不同，
// 所以这里直接遍历 Names 平铺输出。
func formatName(name pkix.Name) string {
	if len(name.Names) == 0 {
		return name.String()
	}

	parts := make([]string, 0, len(name.Names))
	for _, item := range name.Names {
		parts = append(parts, attributeTypeName(item.Type)+"="+formatAttributeValue(item.Value))
	}
	return strings.Join(parts, ", ")
}

// attributeTypeName 取属性类型的短名，未知类型退回 OID 数字串。
func attributeTypeName(oid asn1.ObjectIdentifier) string {
	if name, exists := attributeTypeNames[oid.String()]; exists {
		return name
	}
	return oid.String()
}

// specialChars 会破坏扁平化展示的属性值字符。
const specialChars = "\",+<>#;"

// formatAttributeValue 渲染属性值，必要时做基本转义。
func formatAttributeValue(value any) string {
	text, ok := value.(string)
	if !ok {
		text = fmt.Sprint(value)
	}
	if text == "" {
		return `""`
	}
	if needsQuote(text) {
		return `"` + strings.ReplaceAll(text, `"`, `\"`) + `"`
	}
	return text
}

// needsQuote 判断属性值是否需要加引号。
func needsQuote(text string) bool {
	if strings.TrimSpace(text) != text {
		return true
	}
	for _, r := range text {
		if r < 0x20 || r > 0x7e {
			return true
		}
		if strings.ContainsRune(specialChars, r) {
			return true
		}
	}
	return false
}

// formatSubjectAltName 输出 Node 的 subjectAltName 形式：DNS:a.com, IP Address:1.2.3.4。
func formatSubjectAltName(cert *x509.Certificate) []string {
	items := make([]string, 0, len(cert.DNSNames)+len(cert.IPAddresses)+len(cert.EmailAddresses)+len(cert.URIs))
	for _, name := range cert.DNSNames {
		items = append(items, "DNS:"+name)
	}
	for _, ip := range cert.IPAddresses {
		items = append(items, "IP Address:"+ip.String())
	}
	for _, mail := range cert.EmailAddresses {
		items = append(items, "email:"+mail)
	}
	for _, uri := range cert.URIs {
		items = append(items, "URI:"+uri.String())
	}
	return items
}

// formatSerialNumber 输出大写十六进制序列号，长度补齐到偶数位。
func formatSerialNumber(serial *big.Int) string {
	text := strings.ToUpper(serial.Text(16))
	if len(text)%2 != 0 {
		text = "0" + text
	}
	return text
}

// formatTime 输出 JS toISOString() 的样式：2006-01-02T15:04:05.000Z。
func formatTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000Z")
}

// fingerprint256 计算证书的 SHA-256 指纹。
//
// 格式与 Node 的 fingerprint256 一致：大写十六进制、冒号分隔。
func fingerprint256(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	parts := make([]string, 0, len(sum))
	for _, b := range sum {
		parts = append(parts, fmt.Sprintf("%02X", b))
	}
	return strings.Join(parts, ":")
}

// keyAlgorithm 输出 Node 的 publicKey.asymmetricKeyType 取值。
func keyAlgorithm(publicKey any) string {
	switch publicKey.(type) {
	case *rsa.PublicKey:
		return "rsa"
	case *ecdsa.PublicKey:
		return "ec"
	case ed25519.PublicKey:
		return "ed25519"
	case *dsa.PublicKey:
		return "dsa"
	}
	return "unknown"
}

// keySize 输出公钥长度（位），取不到时返回 nil。
func keySize(publicKey any) *int {
	switch key := publicKey.(type) {
	case *rsa.PublicKey:
		bits := key.N.BitLen()
		return &bits
	case *ecdsa.PublicKey:
		bits := curveBits(key.Curve)
		if bits == 0 {
			return nil
		}
		return &bits
	}
	return nil
}

// curveBits 把椭圆曲线换算成公钥位数，未知曲线返回 0。
func curveBits(curve elliptic.Curve) int {
	if curve == nil || curve.Params() == nil {
		return 0
	}
	switch curve.Params().BitSize {
	case 256, 384, 521:
		return curve.Params().BitSize
	}
	return 0
}

// protocolName 把 Go 的 TLS 版本号映射成 Node 的写法。
func protocolName(version uint16) *string {
	var value string
	switch version {
	case tls.VersionTLS10:
		value = "TLSv1.0"
	case tls.VersionTLS11:
		value = "TLSv1.1"
	case tls.VersionTLS12:
		value = "TLSv1.2"
	case tls.VersionTLS13:
		value = "TLSv1.3"
	default:
		return nil
	}
	return &value
}

// cipherName 输出加密套件名称，取不到时返回 nil。
func cipherName(suite uint16) *string {
	name := tls.CipherSuiteName(suite)
	if name == "" || strings.HasPrefix(name, "0x") {
		return nil
	}
	return &name
}

// timeoutMessage 是连接超时的错误文案。
func timeoutMessage(timeoutMs int) string {
	return fmt.Sprintf("连接超时（%dms）", timeoutMs)
}

// isTimeoutError 判断错误是否由超时引起。
func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, os.ErrDeadlineExceeded)
}
