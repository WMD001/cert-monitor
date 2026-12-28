package collector

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fingerprintPattern 匹配 Node 风格的 fingerprint256。
var fingerprintPattern = regexp.MustCompile(`^[0-9A-F]{2}(:[0-9A-F]{2}){31}$`)

// isoTimePattern 匹配 JS toISOString() 的样式。
var isoTimePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`)

// localCertificate 生成一张本地自签证书。
func localCertificate(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成私钥失败：%v", err)
	}

	template := &x509.Certificate{
		SerialNumber:          big.NewInt(0x0abc),
		Subject:               pkix.Name{CommonName: "localhost", Organization: []string{"Cert Monitor Test"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("生成自签证书失败：%v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("解析自签证书失败：%v", err)
	}
	return cert, key
}

// startTLSServer 起一个本地自签 TLS 监听器，返回监听地址与端口。
func startTLSServer(t *testing.T, cert *x509.Certificate, key *ecdsa.PrivateKey) (string, int) {
	t.Helper()

	tlsCert := tls.Certificate{Certificate: [][]byte{cert.Raw}, PrivateKey: key}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{tlsCert}})
	if err != nil {
		t.Fatalf("启动本地 TLS 服务失败：%v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				tlsConn := conn.(*tls.Conn)
				_ = tlsConn.Handshake()
				_ = tlsConn.Close()
			}()
		}
	}()

	host, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("解析监听地址失败：%v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("解析监听端口失败：%v", err)
	}
	return host, port
}

// TestResolveConnectAddressesRejectsPrivate 校验禁止内网时内网地址被拦截。
func TestResolveConnectAddressesRejectsPrivate(t *testing.T) {
	cases := []string{
		"127.0.0.1",
		"10.1.2.3",
		"192.168.1.1",
		"169.254.169.254",
		"::ffff:169.254.169.254",
	}

	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			addresses, errText := resolveConnectAddresses(raw, false)
			if errText == "" {
				t.Fatalf("内网地址应被拦截，实际得到 %v", addresses)
			}
			if !strings.Contains(errText, "是内网地址，当前配置禁止监控内网地址") {
				t.Fatalf("错误文案不符合预期：%s", errText)
			}
			if !strings.Contains(errText, raw) {
				t.Fatalf("错误文案应包含原始地址 %s：%s", raw, errText)
			}
		})
	}
}

// TestResolveConnectAddressesAllowsPublic 校验公网地址不会被拦截。
func TestResolveConnectAddressesAllowsPublic(t *testing.T) {
	addresses, errText := resolveConnectAddresses("8.8.8.8", false)
	if errText != "" {
		t.Fatalf("公网地址不应被拦截：%s", errText)
	}
	if len(addresses) != 1 || addresses[0] != "8.8.8.8" {
		t.Fatalf("解析结果不符合预期：%v", addresses)
	}
}

// TestResolveConnectAddressesAllowPrivate 校验允许内网时原样返回。
func TestResolveConnectAddressesAllowPrivate(t *testing.T) {
	addresses, errText := resolveConnectAddresses("127.0.0.1", true)
	if errText != "" {
		t.Fatalf("允许内网时不应报错：%s", errText)
	}
	if len(addresses) != 1 || addresses[0] != "127.0.0.1" {
		t.Fatalf("解析结果不符合预期：%v", addresses)
	}
}

// TestResolveConnectAddressesDomainToPrivate 校验域名解析到内网时被拦截。
func TestResolveConnectAddressesDomainToPrivate(t *testing.T) {
	addresses, errText := resolveConnectAddresses("localhost", false)
	if errText == "" {
		t.Fatalf("localhost 应解析到内网地址，实际得到 %v", addresses)
	}
	if !strings.Contains(errText, "解析到内网地址") {
		t.Fatalf("错误文案不符合预期：%s", errText)
	}
	if !strings.Contains(errText, "当前配置禁止监控内网地址") {
		t.Fatalf("错误文案不符合预期：%s", errText)
	}
}

// TestResolveConnectAddressesDomainFailure 校验域名解析失败的文案。
func TestResolveConnectAddressesDomainFailure(t *testing.T) {
	_, errText := resolveConnectAddresses("invalid.invalid", false)
	if errText == "" {
		t.Skip("当前环境的 DNS 会解析 invalid.invalid，跳过")
	}
	if !strings.Contains(errText, "invalid.invalid") {
		t.Fatalf("错误文案不符合预期：%s", errText)
	}
	if !strings.Contains(errText, "解析失败") && !strings.Contains(errText, "没有解析到任何地址") {
		t.Fatalf("错误文案不符合预期：%s", errText)
	}
}

// TestCollectCertificateLocalServer 校验真实握手能拿到完整快照。
func TestCollectCertificateLocalServer(t *testing.T) {
	cert, key := localCertificate(t)
	host, port := startTLSServer(t, cert, key)

	allow := true
	result := CollectCertificate(Target{
		Host:         host,
		Port:         port,
		SNI:          "localhost",
		AllowPrivate: &allow,
	}, 5000, false)

	if !result.OK {
		t.Fatalf("采集应当成功，实际失败：%s", result.Error)
	}
	snapshot := result.Snapshot
	if snapshot == nil {
		t.Fatal("快照不应为 nil")
	}

	if !fingerprintPattern.MatchString(snapshot.Fingerprint256) {
		t.Fatalf("指纹格式不符合预期：%s", snapshot.Fingerprint256)
	}
	if snapshot.Subject != "O=Cert Monitor Test, CN=localhost" {
		t.Fatalf("主体格式不符合预期：%s", snapshot.Subject)
	}
	if snapshot.Issuer != snapshot.Subject {
		t.Fatalf("颁发者格式不符合预期：%s", snapshot.Issuer)
	}

	san := strings.Join(snapshot.SubjectAltName, ", ")
	if !strings.Contains(san, "DNS:localhost") {
		t.Fatalf("SAN 应包含 DNS:localhost，实际 %s", san)
	}
	if !strings.Contains(san, "IP Address:127.0.0.1") {
		t.Fatalf("SAN 应包含 IP Address:127.0.0.1，实际 %s", san)
	}

	if snapshot.Protocol == nil {
		t.Fatal("协议不应为 nil")
	}
	if *snapshot.Protocol != "TLSv1.2" && *snapshot.Protocol != "TLSv1.3" {
		t.Fatalf("协议格式不符合预期：%s", *snapshot.Protocol)
	}
	if snapshot.Cipher == nil || !strings.Contains(*snapshot.Cipher, "_") {
		t.Fatalf("加密套件格式不符合预期：%v", snapshot.Cipher)
	}

	if snapshot.KeyAlgorithm != "ec" {
		t.Fatalf("密钥算法不符合预期：%s", snapshot.KeyAlgorithm)
	}
	if snapshot.KeySize == nil || *snapshot.KeySize != 256 {
		t.Fatalf("密钥长度不符合预期：%v", snapshot.KeySize)
	}
	if snapshot.SignatureAlgorithm == nil || *snapshot.SignatureAlgorithm != "ecdsa-with-SHA256" {
		t.Fatalf("签名算法不符合预期：%v", snapshot.SignatureAlgorithm)
	}
	if snapshot.SerialNumber != "0ABC" {
		t.Fatalf("序列号不符合预期：%s", snapshot.SerialNumber)
	}
	if !isoTimePattern.MatchString(snapshot.ValidFrom) || !isoTimePattern.MatchString(snapshot.ValidTo) {
		t.Fatalf("时间格式不符合预期：%s / %s", snapshot.ValidFrom, snapshot.ValidTo)
	}
	if snapshot.ExpiresAt != snapshot.ValidTo {
		t.Fatalf("到期时间应与有效期结束一致：%s / %s", snapshot.ExpiresAt, snapshot.ValidTo)
	}

	chain := snapshot.Chain
	if chain.Length != 1 {
		t.Fatalf("证书链长度不符合预期：%d", chain.Length)
	}
	if !chain.SelfSigned {
		t.Fatal("自签证书应被识别为自签名")
	}
	if chain.Trusted {
		t.Fatal("自签证书不应被判定为受信任")
	}
	if !chain.HostnameMatches {
		t.Fatal("SAN 覆盖 localhost，主机名应匹配")
	}
	if len(chain.Subjects) != 1 || len(chain.Issuers) != 1 {
		t.Fatalf("证书链展示内容不符合预期：%v / %v", chain.Subjects, chain.Issuers)
	}
	found := false
	for _, item := range chain.Errors {
		if item == "证书为自签名证书，不受系统信任库认可" {
			found = true
		}
	}
	if !found {
		t.Fatalf("证书链错误提示不符合预期：%v", chain.Errors)
	}
}

// TestCollectCertificateHostnameMismatch 校验域名不匹配的判定。
func TestCollectCertificateHostnameMismatch(t *testing.T) {
	cert, key := localCertificate(t)
	host, port := startTLSServer(t, cert, key)

	allow := true
	result := CollectCertificate(Target{
		Host:         host,
		Port:         port,
		SNI:          "wrong.example.com",
		AllowPrivate: &allow,
	}, 5000, false)

	if !result.OK {
		t.Fatalf("采集应当成功，实际失败：%s", result.Error)
	}
	snapshot := result.Snapshot
	if snapshot == nil {
		t.Fatal("快照不应为 nil")
	}
	if snapshot.Chain.HostnameMatches {
		t.Fatal("主机名不应匹配")
	}
	found := false
	for _, item := range snapshot.Chain.Errors {
		if item == "证书未覆盖监控域名 wrong.example.com" {
			found = true
		}
	}
	if !found {
		t.Fatalf("证书链错误提示不符合预期：%v", snapshot.Chain.Errors)
	}
}

// TestCollectCertificateBlockedPrivate 校验禁止内网时直接拒绝。
func TestCollectCertificateBlockedPrivate(t *testing.T) {
	result := CollectCertificate(Target{Host: "127.0.0.1", Port: 443}, 1000, false)
	if result.OK {
		t.Fatal("禁止内网时不应采集成功")
	}
	if !strings.Contains(result.Error, "是内网地址，当前配置禁止监控内网地址") {
		t.Fatalf("错误文案不符合预期：%s", result.Error)
	}
}

// TestCollectCertificateConnectionRefused 校验连不上时返回错误。
func TestCollectCertificateConnectionRefused(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听端口失败：%v", err)
	}
	host, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("解析监听地址失败：%v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("解析监听端口失败：%v", err)
	}
	_ = listener.Close()

	allow := true
	result := CollectCertificate(Target{
		Host:         host,
		Port:         port,
		AllowPrivate: &allow,
	}, 3000, false)

	if result.OK {
		t.Fatal("连不上时不应采集成功")
	}
	if result.Error == "" {
		t.Fatal("错误描述不应为空")
	}
}

// TestCollectCertificateTimeout 校验握手超时的错误文案。
func TestCollectCertificateTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听端口失败：%v", err)
	}
	host, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("解析监听地址失败：%v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("解析监听端口失败：%v", err)
	}

	accepted := make(chan net.Conn, 4)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			// 故意不回应，握手会一直卡着直到超时。
			accepted <- conn
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		for {
			select {
			case conn := <-accepted:
				_ = conn.Close()
			default:
				return
			}
		}
	})

	allow := true
	result := CollectCertificate(Target{
		Host:         host,
		Port:         port,
		AllowPrivate: &allow,
	}, 500, false)

	if result.OK {
		t.Fatal("握手超时时不应采集成功")
	}
	if result.Error != "连接超时（500ms）" {
		t.Fatalf("错误文案不符合预期：%s", result.Error)
	}
}
