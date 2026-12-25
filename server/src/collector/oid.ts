/**
 * 最小 DER 解析器。
 *
 * Node 的 X509Certificate 没有直接暴露签名算法 OID，但证书监控里这是一项关键信息
 * （sha1WithRSA 属于应当被标记的高风险算法），因此这里对原始 DER 做一次浅层解析。
 *
 * Certificate ::= SEQUENCE {
 *   tbsCertificate       TBSCertificate,
 *   signatureAlgorithm   AlgorithmIdentifier,
 *   signatureValue       BIT STRING
 * }
 */

interface Tlv {
  tag: number;
  contentStart: number;
  contentLength: number;
  end: number;
}

function readTlv(buf: Buffer, offset: number): Tlv {
  const tag = buf[offset]!;
  let pos = offset + 1;
  let length = buf[pos]!;
  pos += 1;
  if (length & 0x80) {
    const count = length & 0x7f;
    length = 0;
    for (let i = 0; i < count; i += 1) {
      length = length * 256 + buf[pos]!;
      pos += 1;
    }
  }
  return { tag, contentStart: pos, contentLength: length, end: pos + length };
}

function decodeOid(bytes: Buffer): string {
  if (bytes.length === 0) return '';
  const first = bytes[0]!;
  const parts: number[] = [];
  if (first < 40) {
    parts.push(0, first);
  } else if (first < 80) {
    parts.push(1, first - 40);
  } else {
    parts.push(2, first - 80);
  }
  let value = 0;
  for (let i = 1; i < bytes.length; i += 1) {
    const byte = bytes[i]!;
    value = value * 128 + (byte & 0x7f);
    if ((byte & 0x80) === 0) {
      parts.push(value);
      value = 0;
    }
  }
  return parts.join('.');
}

const OID_NAMES: Record<string, string> = {
  '1.2.840.113549.1.1.4': 'md5WithRSAEncryption',
  '1.2.840.113549.1.1.5': 'sha1WithRSAEncryption',
  '1.2.840.113549.1.1.10': 'rsassaPss',
  '1.2.840.113549.1.1.11': 'sha256WithRSAEncryption',
  '1.2.840.113549.1.1.12': 'sha384WithRSAEncryption',
  '1.2.840.113549.1.1.13': 'sha512WithRSAEncryption',
  '1.2.840.10040.4.3': 'dsa-with-sha1',
  '1.2.840.10045.4.1': 'ecdsa-with-SHA1',
  '1.2.840.10045.4.3.2': 'ecdsa-with-SHA256',
  '1.2.840.10045.4.3.3': 'ecdsa-with-SHA384',
  '1.2.840.10045.4.3.4': 'ecdsa-with-SHA512',
  '1.3.101.112': 'Ed25519',
  '1.3.101.113': 'Ed448',
};

/** 从证书原始 DER 中提取签名算法名称，失败时返回 null */
export function extractSignatureAlgorithm(raw: Buffer): string | null {
  try {
    const certificate = readTlv(raw, 0);
    if (certificate.tag !== 0x30) return null;
    const tbs = readTlv(raw, certificate.contentStart);
    const signatureAlgorithm = readTlv(raw, tbs.end);
    if (signatureAlgorithm.tag !== 0x30) return null;
    const algorithmOid = readTlv(raw, signatureAlgorithm.contentStart);
    const oid = decodeOid(raw.subarray(algorithmOid.contentStart, algorithmOid.end));
    return OID_NAMES[oid] ?? oid;
  } catch {
    return null;
  }
}
