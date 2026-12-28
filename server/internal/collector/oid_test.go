package collector

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"
)

// makeSelfSignedDER 生成一张自签证书的 DER 编码。
//
// x509.CreateCertificate 的第 4 个参数要公钥、第 5 个参数要私钥，
// 两个都传私钥会被拒绝。
func makeSelfSignedDER(t *testing.T, publicKey any, privateKey any) []byte {
	t.Helper()

	template := &x509.Certificate{
		SerialNumber: big.NewInt(0x1234),
		Subject:      pkix.Name{CommonName: "oid-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, publicKey, privateKey)
	if err != nil {
		t.Fatalf("生成自签证书失败：%v", err)
	}
	return der
}

// TestExtractSignatureAlgorithmRSA 校验 RSA 证书解析出 sha256WithRSAEncryption。
func TestExtractSignatureAlgorithmRSA(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成 RSA 私钥失败：%v", err)
	}

	got := ExtractSignatureAlgorithm(makeSelfSignedDER(t, &key.PublicKey, key))
	if got == nil {
		t.Fatal("解析结果不应为 nil")
	}
	if *got != "sha256WithRSAEncryption" {
		t.Fatalf("签名算法解析错误：期望 sha256WithRSAEncryption，实际 %s", *got)
	}
}

// TestExtractSignatureAlgorithmECDSA 校验 ECDSA 证书解析出 ecdsa-with-SHA256。
func TestExtractSignatureAlgorithmECDSA(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成 ECDSA 私钥失败：%v", err)
	}

	got := ExtractSignatureAlgorithm(makeSelfSignedDER(t, &key.PublicKey, key))
	if got == nil {
		t.Fatal("解析结果不应为 nil")
	}
	if *got != "ecdsa-with-SHA256" {
		t.Fatalf("签名算法解析错误：期望 ecdsa-with-SHA256，实际 %s", *got)
	}
}

// TestDecodeOid 校验 OID 字节到点分十进制字符串的转换。
func TestDecodeOid(t *testing.T) {
	cases := []struct {
		name     string
		bytes    []byte
		expected string
	}{
		{name: "sha1WithRSAEncryption", bytes: []byte{0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x01, 0x05}, expected: "1.2.840.113549.1.1.5"},
		{name: "sha256WithRSAEncryption", bytes: []byte{0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x01, 0x0b}, expected: "1.2.840.113549.1.1.11"},
		{name: "ecdsa-with-SHA256", bytes: []byte{0x2a, 0x86, 0x48, 0xce, 0x3d, 0x04, 0x03, 0x02}, expected: "1.2.840.10045.4.3.2"},
		{name: "空内容", bytes: []byte{}, expected: ""},
	}

	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			if got := decodeOid(item.bytes); got != item.expected {
				t.Fatalf("OID 解码错误：期望 %s，实际 %s", item.expected, got)
			}
		})
	}
}

// TestOIDNamesTable 校验已知 OID 能命中名称表。
func TestOIDNamesTable(t *testing.T) {
	cases := map[string]string{
		"1.2.840.113549.1.1.5":  "sha1WithRSAEncryption",
		"1.2.840.113549.1.1.11": "sha256WithRSAEncryption",
		"1.2.840.10045.4.3.2":   "ecdsa-with-SHA256",
		"1.3.101.112":           "Ed25519",
	}

	for oid, expected := range cases {
		name, exists := oidNames[oid]
		if !exists {
			t.Fatalf("名称表缺少 OID %s", oid)
		}
		if name != expected {
			t.Fatalf("OID %s 的名称错误：期望 %s，实际 %s", oid, expected, name)
		}
	}
}

// TestExtractSignatureAlgorithmInvalid 校验非法输入返回 nil。
func TestExtractSignatureAlgorithmInvalid(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
	}{
		{name: "空输入", raw: nil},
		{name: "空切片", raw: []byte{}},
		{name: "不是 SEQUENCE", raw: []byte{0x02, 0x01, 0x00}},
		{name: "内容被截断", raw: []byte{0x30, 0x10, 0x02}},
		{name: "长度字段不完整", raw: []byte{0x30, 0x84}},
	}

	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			if got := ExtractSignatureAlgorithm(item.raw); got != nil {
				t.Fatalf("非法输入应返回 nil，实际 %s", *got)
			}
		})
	}
}
