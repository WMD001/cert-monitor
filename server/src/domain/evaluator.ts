import { SEVERITY_RANK, type MonitorStatus, type Severity } from './types.js';

/**
 * 证书链验证结论
 */
export interface ChainInfo {
  length: number;
  selfSigned: boolean;
  trusted: boolean;
  /** 证书是否覆盖当前监控的域名 */
  hostnameMatches: boolean;
  /** 链上每张证书的主体，按叶子→根顺序 */
  subjects: string[];
  /** 链上每张证书的颁发者，按叶子→根顺序 */
  issuers: string[];
  /** 验证过程中的问题描述 */
  errors: string[];
}

export interface CertificateSnapshot {
  subject: string;
  subjectAltName: string[];
  issuer: string;
  serialNumber: string;
  validFrom: string;
  validTo: string;
  expiresAt: string;
  fingerprint256: string;
  keyAlgorithm: string;
  keySize: number | null;
  signatureAlgorithm: string | null;
  protocol: string | null;
  cipher: string | null;
  chain: ChainInfo;
}

export interface EvaluationInput {
  snapshot: CertificateSnapshot | null;
  error?: string | null;
  /** 生效的到期预警档位（天），从大到小排序；不传则用默认的 30/15/7/3 */
  thresholds?: number[];
  now?: Date;
}

export interface Evaluation {
  status: MonitorStatus;
  severity: Severity;
  /** 剩余天数（可为负，表示已过期） */
  daysRemaining: number | null;
  /** 证书到期时间（ISO） */
  expiresAt: string | null;
  /** 命中的到期档位（天），null 表示未命中任何档位 */
  tier: number | null;
  /** 附加问题（证书链、域名等），用于详情页展示 */
  issues: string[];
}

const DEFAULT_THRESHOLDS = [30, 15, 7, 3];

/**
 * 根据剩余天数判定命中的预警档位。
 *
 * 档位的含义是「剩余天数不超过这个数就进入该档」，
 * 所以命中的应该是**最紧的那一档**（阈值最小且仍覆盖剩余天数）。
 * 例：thresholds=[30,15,7,3]，剩余 29 天 -> 命中 30 档；剩余 12 天 -> 命中 15 档；
 * 剩余 5 天 -> 命中 7 档；剩余 2 天 -> 命中 3 档。
 */
export function resolveTier(daysRemaining: number, thresholds: number[]): number | null {
  // 升序遍历：第一个满足 daysRemaining <= threshold 的阈值就是命中的档位
  const sorted = [...thresholds].sort((a, b) => a - b);
  for (const threshold of sorted) {
    if (daysRemaining <= threshold) return threshold;
  }
  return null;
}

/** 档位 -> 严重级别 */
function tierSeverity(tier: number): Severity {
  if (tier <= 3) return 'critical';
  if (tier <= 7) return 'warning';
  if (tier <= 15) return 'warning';
  return 'info';
}

const STATUS_PRIORITY: Record<MonitorStatus, number> = {
  unreachable: 6,
  expired: 5,
  hostname_mismatch: 4,
  expiring_soon: 3,
  untrusted_chain: 2,
  healthy: 1,
};

/**
 * 把一次检测结果转成监控状态。
 *
 * 关键设计：多种问题可以同时存在（例如证书既不受信又将在 2 天后过期）。
 * 这里不是简单取第一个命中的状态，而是收集所有候选项，再按“严重级别优先、同级按状态权重”选出主状态，
 * 这样不会因为“链不受信”这种常驻问题而掩盖“马上要过期”这种紧急问题。
 */
export function evaluate(input: EvaluationInput): Evaluation {
  const { snapshot, error, thresholds = DEFAULT_THRESHOLDS } = input;
  const now = input.now ?? new Date();

  if (!snapshot) {
    return {
      status: 'unreachable',
      severity: 'critical',
      daysRemaining: null,
      expiresAt: null,
      tier: null,
      issues: [error ?? '无法建立 TLS 连接或未获取到证书'],
    };
  }

  const expiresAt = new Date(snapshot.expiresAt);
  const msRemaining = expiresAt.getTime() - now.getTime();
  const daysRemaining = Math.floor(msRemaining / 86_400_000);
  const tier = daysRemaining >= 0 ? resolveTier(daysRemaining, thresholds) : null;
  const issues: string[] = [];

  const candidates: Array<{ status: MonitorStatus; severity: Severity }> = [];

  if (daysRemaining < 0) {
    candidates.push({ status: 'expired', severity: 'critical' });
    issues.push(`证书已于 ${snapshot.expiresAt} 过期 ${Math.abs(daysRemaining)} 天`);
  } else if (tier !== null) {
    candidates.push({ status: 'expiring_soon', severity: tierSeverity(tier) });
    issues.push(`证书将在 ${daysRemaining} 天后到期（${snapshot.expiresAt}）`);
  } else {
    candidates.push({ status: 'healthy', severity: 'info' });
  }

  if (!snapshot.chain.trusted) {
    if (snapshot.chain.selfSigned) {
      candidates.push({ status: 'untrusted_chain', severity: 'warning' });
      issues.push('证书为自签名证书，不受系统信任库认可');
    } else {
      candidates.push({ status: 'untrusted_chain', severity: 'warning' });
      issues.push('证书链无法回溯到受信任的根证书');
    }
  }

  if (!snapshot.chain.hostnameMatches) {
    candidates.push({ status: 'hostname_mismatch', severity: 'critical' });
    issues.push('证书的 SAN/CN 未包含当前监控的域名');
  }

  for (const issue of snapshot.chain.errors) {
    issues.push(issue);
  }

  const chosen = candidates.reduce((best, current) => {
    const bestRank = SEVERITY_RANK[best.severity];
    const currentRank = SEVERITY_RANK[current.severity];
    if (currentRank > bestRank) return current;
    if (currentRank === bestRank && STATUS_PRIORITY[current.status] > STATUS_PRIORITY[best.status]) {
      return current;
    }
    return best;
  });

  return {
    status: chosen.status,
    severity: chosen.severity,
    daysRemaining,
    expiresAt: snapshot.expiresAt,
    tier,
    issues,
  };
}
