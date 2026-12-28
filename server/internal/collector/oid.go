package collector

import (
	"strconv"
	"strings"
)

// 最小 DER 解析器。
//
// Go 的 x509.Certificate 只给出签名算法的枚举值，拿不到 OID 原文，
// 但证书监控需要它来判断是否使用了 sha1WithRSA 这类高风险算法，
// 因此这里对原始 DER 做一次浅层解析。
//
// Certificate ::= SEQUENCE {
//   tbsCertificate       TBSCertificate,
//   signatureAlgorithm   AlgorithmIdentifier,
//   signatureValue       BIT STRING
// }

// tlv 一个 DER TLV 结构。
type tlv struct {
	tag           byte
	contentStart  int
	contentLength int
	end           int
}

// readTlv 从 offset 处读取一个 DER TLV，越界或格式非法时返回 false。
func readTlv(buf []byte, offset int) (tlv, bool) {
	if offset < 0 || offset >= len(buf) {
		return tlv{}, false
	}

	tag := buf[offset]
	pos := offset + 1
	if pos >= len(buf) {
		return tlv{}, false
	}

	length := int(buf[pos])
	pos++
	if length&0x80 != 0 {
		count := length & 0x7f
		if count == 0 {
			// 不定长编码，证书里不会出现，直接判失败。
			return tlv{}, false
		}
		length = 0
		for i := 0; i < count; i++ {
			if pos >= len(buf) {
				return tlv{}, false
			}
			length = length*256 + int(buf[pos])
			pos++
		}
	}

	if pos+length > len(buf) {
		return tlv{}, false
	}
	return tlv{tag: tag, contentStart: pos, contentLength: length, end: pos + length}, true
}

// decodeOid 把 OID 的内容字节解成点分十进制字符串。
func decodeOid(bytes []byte) string {
	if len(bytes) == 0 {
		return ""
	}

	first := bytes[0]
	parts := make([]string, 0, 8)
	switch {
	case first < 40:
		parts = append(parts, "0", strconv.Itoa(int(first)))
	case first < 80:
		parts = append(parts, "1", strconv.Itoa(int(first-40)))
	default:
		parts = append(parts, "2", strconv.Itoa(int(first-80)))
	}

	value := 0
	for i := 1; i < len(bytes); i++ {
		b := bytes[i]
		value = value*128 + int(b&0x7f)
		if b&0x80 == 0 {
			parts = append(parts, strconv.Itoa(value))
			value = 0
		}
	}
	return strings.Join(parts, ".")
}

// oidNames 已知的签名算法 OID 与名称对照。
var oidNames = map[string]string{
	"1.2.840.113549.1.1.4":  "md5WithRSAEncryption",
	"1.2.840.113549.1.1.5":  "sha1WithRSAEncryption",
	"1.2.840.113549.1.1.10": "rsassaPss",
	"1.2.840.113549.1.1.11": "sha256WithRSAEncryption",
	"1.2.840.113549.1.1.12": "sha384WithRSAEncryption",
	"1.2.840.113549.1.1.13": "sha512WithRSAEncryption",
	"1.2.840.10040.4.3":     "dsa-with-sha1",
	"1.2.840.10045.4.1":     "ecdsa-with-SHA1",
	"1.2.840.10045.4.3.2":   "ecdsa-with-SHA256",
	"1.2.840.10045.4.3.3":   "ecdsa-with-SHA384",
	"1.2.840.10045.4.3.4":   "ecdsa-with-SHA512",
	"1.3.101.112":           "Ed25519",
	"1.3.101.113":           "Ed448",
}

// ExtractSignatureAlgorithm 从证书原始 DER 中提取签名算法名称，解析失败时返回 nil。
//
// 命中 oidNames 表时返回表里的名字，否则返回 OID 数字串，
// 例如 1.2.840.113549.1.1.11 会得到 sha256WithRSAEncryption。
func ExtractSignatureAlgorithm(raw []byte) *string {
	certificate, ok := readTlv(raw, 0)
	if !ok || certificate.tag != 0x30 {
		return nil
	}

	tbs, ok := readTlv(raw, certificate.contentStart)
	if !ok {
		return nil
	}

	signatureAlgorithm, ok := readTlv(raw, tbs.end)
	if !ok || signatureAlgorithm.tag != 0x30 {
		return nil
	}

	algorithmOid, ok := readTlv(raw, signatureAlgorithm.contentStart)
	if !ok {
		return nil
	}

	oid := decodeOid(raw[algorithmOid.contentStart:algorithmOid.end])
	name := oid
	if known, exists := oidNames[oid]; exists {
		name = known
	}
	return &name
}
