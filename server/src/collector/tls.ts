import net from 'node:net';
import tls from 'node:tls';
import dns from 'node:dns';
import { X509Certificate, type KeyObject } from 'node:crypto';
import { domainToASCII } from 'node:url';
import { config } from '../config.js';
import type { CertificateSnapshot, ChainInfo } from '../domain/evaluator.js';
import { isPrivateAddress } from '../lib/network.js';
import { extractSignatureAlgorithm } from './oid.js';

export interface TlsTarget {
  host: string;
  port: number;
  /** SNI 主机名，默认取 host */
  sni?: string | null;
  /** 指定解析 IP（用于内网证书或 SNI 路由场景） */
  resolveIp?: string | null;
  /** 是否允许连接内网地址，默认按全局配置 */
  allowPrivate?: boolean;
}

export type CollectResult =
  | { ok: true; snapshot: CertificateSnapshot }
  | { ok: false; error: string };

/** getPeerCertificate 返回对象的最小结构视图，用于遍历证书链 */
interface PeerLike {
  raw?: Buffer;
  issuerCertificate?: PeerLike;
}

/**
 * 系统内置的受信任根证书集，进程内只解析一次。
 * 用于判断服务端发来的证书链能否回溯到系统信任库。
 */
const TRUSTED_ROOTS: X509Certificate[] = (() => {
  const roots: X509Certificate[] = [];
  for (const pem of tls.rootCertificates) {
    try {
      roots.push(new X509Certificate(pem));
    } catch {
      // 单个内置证书解析失败不影响整体
    }
  }
  return roots;
})();

function safeVerify(cert: X509Certificate, publicKey: unknown): boolean {
  try {
    return cert.verify(publicKey as never);
  } catch {
    return false;
  }
}

function safeCheckIssued(cert: X509Certificate, issuer: X509Certificate): boolean {
  try {
    return cert.checkIssued(issuer);
  } catch {
    return false;
  }
}

/**
 * 归一化 X.509 名称，避免不同来源的证书在空格/逗号格式上的细微差异导致匹配失败。
 */
function normalizeName(name: string): string {
  return name
    .replace(/\s*=\s*/g, '=')
    .replace(/,\s*/g, ',')
    .replace(/\s+/g, ' ')
    .trim();
}

/** 受信任根证书的指纹集合 */
const TRUSTED_ROOT_FINGERPRINTS = new Set(TRUSTED_ROOTS.map((root) => root.fingerprint256));

/** 受信任根证书按主体名建索引，避免每次都全表扫描 */
const ROOTS_BY_SUBJECT = new Map<string, X509Certificate[]>();
for (const root of TRUSTED_ROOTS) {
  const key = normalizeName(root.subject);
  const list = ROOTS_BY_SUBJECT.get(key);
  if (list) {
    list.push(root);
  } else {
    ROOTS_BY_SUBJECT.set(key, [root]);
  }
}

function isTrustedRoot(cert: X509Certificate): boolean {
  return TRUSTED_ROOT_FINGERPRINTS.has(cert.fingerprint256);
}

/** 解析 Node 返回的 subjectAltName 字符串为数组 */
function parseSan(raw: string | undefined): string[] {
  if (!raw) return [];
  return raw
    .split(',')
    .map((item) => item.trim())
    .filter((item) => item.length > 0);
}

/**
 * 把 X509Certificate 的 "Dec 24 00:00:00 2026 GMT" 形式转成 ISO 字符串。
 * 直接依赖 Date.parse 在不同 Node 版本上对双空格格式的解析并不稳定，因此自己处理。
 */
function parseX509Date(value: string): string {
  const match = value.match(/^(\w{3})\s+(\d{1,2})\s+(\d{2}):(\d{2}):(\d{2})\s+(\d{4})/);
  if (match) {
    const months: Record<string, number> = {
      Jan: 0, Feb: 1, Mar: 2, Apr: 3, May: 4, Jun: 5,
      Jul: 6, Aug: 7, Sep: 8, Oct: 9, Nov: 10, Dec: 11,
    };
    const month = months[match[1]!];
    if (month !== undefined) {
      return new Date(
        Date.UTC(
          Number(match[6]),
          month,
          Number(match[2]),
          Number(match[3]),
          Number(match[4]),
          Number(match[5]),
        ),
      ).toISOString();
    }
  }
  const parsed = new Date(value);
  return Number.isNaN(parsed.getTime()) ? value : parsed.toISOString();
}

/**
 * 从 getPeerCertificate(true) 的结果中收集证书链。
 *
 * 重要：Node 返回的 issuerCertificate 链并不等于「服务器发来的链」。
 * 它会用本地信任库补齐签发者，而根证书的签发者会指回自身，从而形成循环引用
 * （实测 baidu.com 的链在第 4 张证书后开始无限重复）。
 * 因此这里按指纹去重，一旦遇到重复立即停止，既避免死循环，也保证链的顺序有效。
 */
function collectChainCerts(peer: unknown): X509Certificate[] {
  const chain: X509Certificate[] = [];
  const seen = new Set<string>();
  let current: PeerLike | undefined = peer as PeerLike;
  let guard = 0;

  while (current?.raw && guard < 30) {
    let cert: X509Certificate;
    try {
      cert = new X509Certificate(current.raw);
    } catch {
      break;
    }
    const fingerprint = cert.fingerprint256;
    if (seen.has(fingerprint)) break;
    seen.add(fingerprint);
    chain.push(cert);
    current = current.issuerCertificate;
    guard += 1;
  }
  return chain;
}

/**
 * 公钥长度（位）。
 * RSA 从 modulusLength 取；EC 没有固定长度，按命名曲线换算；
 * 两者都取不到时回退到 OpenSSL 给出的 bits。
 */
const CURVE_BITS: Record<string, number> = {
  'prime256v1': 256,
  'secp256k1': 256,
  'secp256r1': 256,
  'secp384r1': 384,
  'secp521r1': 521,
};

function resolveKeySize(publicKey: KeyObject, fallback?: number): number | null {
  const details = publicKey.asymmetricKeyDetails as
    | { modulusLength?: number; namedCurve?: string }
    | undefined;
  if (typeof details?.modulusLength === 'number') return details.modulusLength;
  if (details?.namedCurve) {
    const bits = CURVE_BITS[details.namedCurve.toLowerCase()];
    if (bits) return bits;
  }
  return typeof fallback === 'number' && fallback > 0 ? fallback : null;
}

/**
 * 校验证书链。
 *
 * 不直接依赖 Node 预构建的 issuerCertificate 顺序（它可能带循环引用或错序），
 * 而是从叶子证书开始自行构建验证路径。每一跳都要求「颁发者名称匹配 + 签名可验证」，
 * 严格情况下额外要求 AKID/SKI 匹配；只有最终落到系统信任库中的根证书才算可信。
 */
function verifyChain(chain: X509Certificate[], hostname: string): ChainInfo {
  const errors: string[] = [];
  const leaf = chain[0];
  if (!leaf) {
    return {
      length: 0,
      selfSigned: false,
      trusted: false,
      hostnameMatches: false,
      subjects: [],
      issuers: [],
      errors: ['未获取到证书链'],
    };
  }

  const selfSigned = leaf.subject === leaf.issuer && safeVerify(leaf, leaf.publicKey);

  const intermediates = chain.slice(1);
  const path: X509Certificate[] = [leaf];
  const visited = new Set<string>([leaf.fingerprint256]);
  let current = leaf;
  let trusted = false;
  let relaxedHop = false;

  for (let depth = 0; depth < 15; depth += 1) {
    if (isTrustedRoot(current)) {
      trusted = true;
      break;
    }

    const issuerName = normalizeName(current.issuer);
    const candidates = [
      ...intermediates.filter((cert) => normalizeName(cert.subject) === issuerName),
      ...(ROOTS_BY_SUBJECT.get(issuerName) ?? []),
    ];

    // 候选签发者必须与当前证书构成真实的签发关系
    const isValidIssuer = (candidate: X509Certificate): boolean =>
      !visited.has(candidate.fingerprint256) &&
      safeCheckIssued(current, candidate) &&
      safeVerify(current, candidate.publicKey);

    // 交叉签名场景下 AKID 可能指向另一把根证书的公钥，此时放宽到「签名可验证」
    const isRelaxedIssuer = (candidate: X509Certificate): boolean =>
      !visited.has(candidate.fingerprint256) && safeVerify(current, candidate.publicKey);

    const strict = candidates.filter(isValidIssuer);
    const relaxed = candidates.filter(isRelaxedIssuer);

    // 关键：优先选择「本身就是受信任根证书」的签发者。
    // 交叉签名链中，同名同公钥的证书会有多个版本（服务器发的是交叉签名版，
    // 信任库里存的是自签版），若顺着服务器那版继续往下走会走到非信任锚而误判。
    const issuer =
      strict.find((candidate) => isTrustedRoot(candidate)) ??
      strict[0] ??
      relaxed.find((candidate) => isTrustedRoot(candidate)) ??
      relaxed[0];

    if (issuer && relaxed.includes(issuer) && !strict.includes(issuer)) {
      relaxedHop = true;
    }

    if (!issuer) break;
    path.push(issuer);
    visited.add(issuer.fingerprint256);
    current = issuer;
  }

  if (!trusted) {
    errors.push(
      selfSigned
        ? '证书为自签名证书，不受系统信任库认可'
        : '证书链无法回溯到系统受信任的根证书',
    );
  } else if (relaxedHop) {
    errors.push('证书链存在交叉签名，已按名称与签名进行校验');
  }

  // 主机名校验：域名走 checkHost，IP 走 checkIP
  let hostnameMatches = false;
  try {
    const ascii = domainToASCII(hostname) || hostname;
    hostnameMatches = net.isIP(ascii)
      ? leaf.checkIP(ascii) !== undefined
      : leaf.checkHost(ascii) !== undefined;
  } catch {
    hostnameMatches = false;
  }

  if (!hostnameMatches) {
    errors.push(`证书未覆盖监控域名 ${hostname}`);
  }

  return {
    length: path.length,
    selfSigned,
    trusted,
    hostnameMatches,
    subjects: path.map((cert) => cert.subject),
    issuers: path.map((cert) => cert.issuer),
    errors,
  };
}

/**
 * 决定实际要连接的地址。
 *
 * 允许内网时保持原样（交给系统解析），行为不变。
 * 禁止内网时先自己解析域名，逐个检查解析结果，
 * 解析到内网地址就拒绝连接——这是防内网代理扫描的关键一步，
 * 只在创建监控项时检查 host 字段是不够的，域名随时可能解析到内网。
 */
async function resolveConnectAddresses(
  raw: string,
  allowPrivate: boolean,
): Promise<{ addresses: string[] } | { error: string }> {
  if (allowPrivate) {
    return { addresses: [raw] };
  }

  if (net.isIP(raw)) {
    if (isPrivateAddress(raw)) {
      return { error: `目标 ${raw} 是内网地址，当前配置禁止监控内网地址` };
    }
    return { addresses: [raw] };
  }

  let resolved: Array<{ address: string; family: number }>;
  try {
    resolved = await dns.promises.lookup(raw, { all: true });
  } catch (error) {
    return { error: `域名 ${raw} 解析失败：${error instanceof Error ? error.message : String(error)}` };
  }

  if (resolved.length === 0) {
    return { error: `域名 ${raw} 没有解析到任何地址` };
  }

  const allowed = resolved.filter((item) => !isPrivateAddress(item.address));
  if (allowed.length === 0) {
    const list = resolved.map((item) => item.address).join('、');
    return { error: `域名 ${raw} 解析到内网地址（${list}），当前配置禁止监控内网地址` };
  }

  // IPv4 优先，IPv6 作为备选
  allowed.sort((a, b) => a.family - b.family);
  return { addresses: allowed.map((item) => item.address) };
}

/**
 * 建立一次 TLS 握手并抓取服务端证书链。
 *
 * 关键点：这里必须使用 rejectUnauthorized: false。
 * 如果用 true，证书过期 / 不受信时握手会直接失败，反而拿不到证书内容，
 * 就无法区分“已过期”“链不受信”“域名不匹配”这些不同结论。
 * 校验改由本地在 verifyChain 中完成。
 */
export async function collectCertificate(
  target: TlsTarget,
  timeoutMs: number,
): Promise<CollectResult> {
  const allowPrivate = target.allowPrivate ?? config.security.allowPrivateTargets;
  const servername = target.sni ?? target.host;
  const raw = target.resolveIp ?? target.host;

  const candidates = await resolveConnectAddresses(raw, allowPrivate);
  if ('error' in candidates) {
    return { ok: false, error: candidates.error };
  }

  let lastError = `无法连接 ${target.host}:${target.port}`;
  for (const address of candidates.addresses) {
    const result = await connectOnce(address, target, servername, timeoutMs);
    if (result.ok) return result;
    lastError = result.error;
  }
  return { ok: false, error: lastError };
}

/** 对单个地址建立一次握手 */
function connectOnce(
  address: string,
  target: TlsTarget,
  servername: string,
  timeoutMs: number,
): Promise<CollectResult> {
  return new Promise<CollectResult>((resolve) => {
    let settled = false;
    let socket: tls.TLSSocket | undefined;

    const finish = (result: CollectResult): void => {
      if (settled) return;
      settled = true;
      try {
        socket?.destroy();
      } catch {
        // ignore
      }
      resolve(result);
    };

    const options: tls.ConnectionOptions = {
      host: address,
      port: target.port,
      rejectUnauthorized: false,
      timeout: timeoutMs,
    };
    // SNI 不能是 IP 字面量，否则部分服务端会直接中断握手
    if (servername && !net.isIP(servername)) {
      options.servername = servername;
    }

    try {
      socket = tls.connect(options);
    } catch (error) {
      finish({ ok: false, error: error instanceof Error ? error.message : String(error) });
      return;
    }

    socket.once('secureConnect', () => {
      try {
        const peer = socket!.getPeerCertificate(true);
        if (!peer || !peer.raw) {
          finish({ ok: false, error: 'TLS 握手成功但未返回对端证书' });
          return;
        }

        // 收集证书链
        const chain = collectChainCerts(peer);
        if (chain.length === 0) {
          finish({ ok: false, error: 'TLS 握手成功但未返回对端证书' });
          return;
        }
        const leaf = chain[0]!;
        const hostname = servername || target.host;
        const chainInfo = verifyChain(chain, hostname);

        const keySize = resolveKeySize(leaf.publicKey, peer.bits);

        const snapshot: CertificateSnapshot = {
          subject: leaf.subject,
          subjectAltName: parseSan((leaf as unknown as { subjectAltName?: string }).subjectAltName),
          issuer: leaf.issuer,
          serialNumber: leaf.serialNumber,
          validFrom: parseX509Date(leaf.validFrom),
          validTo: parseX509Date(leaf.validTo),
          expiresAt: parseX509Date(leaf.validTo),
          fingerprint256: leaf.fingerprint256,
          keyAlgorithm: leaf.publicKey.asymmetricKeyType ?? 'unknown',
          keySize,
          signatureAlgorithm: extractSignatureAlgorithm(leaf.raw),
          protocol: socket!.getProtocol() ?? null,
          cipher: socket!.getCipher()?.name ?? null,
          chain: chainInfo,
        };

        finish({ ok: true, snapshot });
      } catch (error) {
        finish({ ok: false, error: error instanceof Error ? error.message : String(error) });
      }
    });

    socket.once('error', (error: Error) => {
      finish({ ok: false, error: error.message });
    });

    socket.once('timeout', () => {
      finish({ ok: false, error: `连接超时（${timeoutMs}ms）` });
    });
  });
}
