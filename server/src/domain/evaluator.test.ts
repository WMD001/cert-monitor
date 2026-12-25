import { test } from 'node:test';
import assert from 'node:assert/strict';
import { evaluate, resolveTier, type CertificateSnapshot } from './evaluator.js';

const THRESHOLDS = [30, 15, 7, 3];

/** 造一份可用的证书快照，默认 90 天后到期 */
function snapshot(days: number, overrides: Partial<CertificateSnapshot> = {}): CertificateSnapshot {
  const expiresAt = new Date(Date.now() + days * 86_400_000);
  return {
    subject: 'CN=example.com',
    subjectAltName: ['example.com'],
    issuer: 'CN=Example CA',
    serialNumber: '01',
    validFrom: new Date(Date.now() - 86_400_000).toISOString(),
    validTo: expiresAt.toISOString(),
    expiresAt: expiresAt.toISOString(),
    fingerprint256: 'AA:BB:CC',
    keyAlgorithm: 'RSA',
    keySize: 2048,
    signatureAlgorithm: 'SHA256',
    protocol: 'TLSv1.3',
    cipher: 'TLS_AES_128_GCM_SHA256',
    chain: {
      length: 3,
      selfSigned: false,
      trusted: true,
      hostnameMatches: true,
      subjects: ['CN=example.com'],
      issuers: ['CN=Example CA'],
      errors: [],
    },
    ...overrides,
  };
}

test('档位判定命中最紧的那一档', () => {
  // 关键回归：以前按降序取首个匹配，档位恒为 30，四级预警退化成一级
  assert.equal(resolveTier(29, THRESHOLDS), 30);
  assert.equal(resolveTier(20, THRESHOLDS), 30);
  // 16 天还没进入 15 天窗口，仍在 30 天档
  assert.equal(resolveTier(16, THRESHOLDS), 30);
  assert.equal(resolveTier(15, THRESHOLDS), 15);
  assert.equal(resolveTier(12, THRESHOLDS), 15);
  // 8 天还没进入 7 天窗口
  assert.equal(resolveTier(8, THRESHOLDS), 15);
  assert.equal(resolveTier(7, THRESHOLDS), 7);
  assert.equal(resolveTier(5, THRESHOLDS), 7);
  // 4 天还没进入 3 天窗口
  assert.equal(resolveTier(4, THRESHOLDS), 7);
  assert.equal(resolveTier(3, THRESHOLDS), 3);
  assert.equal(resolveTier(2, THRESHOLDS), 3);
  assert.equal(resolveTier(0, THRESHOLDS), 3);
});

test('档位随剩余天数单调递减', () => {
  const tiers = [29, 12, 5, 2].map((days) => resolveTier(days, THRESHOLDS));
  assert.deepEqual(tiers, [30, 15, 7, 3]);
  for (let index = 1; index < tiers.length; index += 1) {
    assert.ok(
      (tiers[index] ?? 0) < (tiers[index - 1] ?? 0),
      `档位 ${tiers[index]} 应小于 ${tiers[index - 1]}`,
    );
  }
});

test('未命中任何档位时返回 null', () => {
  assert.equal(resolveTier(31, THRESHOLDS), null);
  assert.equal(resolveTier(365, THRESHOLDS), null);
});

test('自定义档位同样按最紧档命中', () => {
  // 25 天还没进入 20 天窗口，命中的是 60 档
  assert.equal(resolveTier(25, [60, 20]), 60);
  // 5 天同时落在两个窗口内，取最紧的 20 档
  assert.equal(resolveTier(5, [60, 20]), 20);
  assert.equal(resolveTier(65, [60, 20]), null);
});

test('档位不受传入顺序影响', () => {
  assert.equal(resolveTier(12, [3, 30, 7, 15]), 15);
  assert.equal(resolveTier(12, [15, 30, 3, 7]), 15);
});

test('剩余 12 小时属于 3 天档，严重级别为 critical', () => {
  const twelveHours = new Date(Date.now() + 12 * 3_600_000).toISOString();
  const result = evaluate({ snapshot: snapshot(0, { expiresAt: twelveHours }) });
  assert.equal(result.tier, 3);
  assert.equal(result.severity, 'critical');
  assert.equal(result.status, 'expiring_soon');
});

test('各档位对应的严重级别', () => {
  const cases: Array<[number, string]> = [
    [29, 'info'],
    [12, 'warning'],
    [5, 'warning'],
    [2, 'critical'],
  ];
  for (const [days, severity] of cases) {
    const result = evaluate({ snapshot: snapshot(days) });
    assert.equal(result.severity, severity, `剩余 ${days} 天应为 ${severity}`);
    assert.equal(result.status, 'expiring_soon');
  }
});

test('证书充足时状态为 healthy', () => {
  const result = evaluate({ snapshot: snapshot(90) });
  assert.equal(result.status, 'healthy');
  assert.equal(result.severity, 'info');
  assert.equal(result.tier, null);
  assert.equal(result.daysRemaining, 90);
});

test('证书已过期时状态为 expired 且级别 critical', () => {
  const result = evaluate({ snapshot: snapshot(-3) });
  assert.equal(result.status, 'expired');
  assert.equal(result.severity, 'critical');
  assert.equal(result.tier, null);
});

test('无法连接时状态为 unreachable', () => {
  const result = evaluate({ snapshot: null, error: '连接超时' });
  assert.equal(result.status, 'unreachable');
  assert.equal(result.severity, 'critical');
  assert.deepEqual(result.issues, ['连接超时']);
});

test('证书链不受信时状态为 untrusted_chain', () => {
  const result = evaluate({
    snapshot: snapshot(90, {
      chain: {
        length: 1,
        selfSigned: true,
        trusted: false,
        hostnameMatches: true,
        subjects: ['CN=example.com'],
        issuers: ['CN=example.com'],
        errors: [],
      },
    }),
  });
  assert.equal(result.status, 'untrusted_chain');
  assert.equal(result.severity, 'warning');
});

test('域名不匹配时状态为 hostname_mismatch', () => {
  const result = evaluate({
    snapshot: snapshot(90, {
      chain: {
        length: 3,
        selfSigned: false,
        trusted: true,
        hostnameMatches: false,
        subjects: ['CN=other.com'],
        issuers: ['CN=Example CA'],
        errors: [],
      },
    }),
  });
  assert.equal(result.status, 'hostname_mismatch');
  assert.equal(result.severity, 'critical');
});

test('紧急问题优先于常驻问题', () => {
  // 既不受信又只剩 2 天：critical 的过期问题应当胜出
  const result = evaluate({
    snapshot: snapshot(2, {
      chain: {
        length: 1,
        selfSigned: true,
        trusted: false,
        hostnameMatches: true,
        subjects: ['CN=example.com'],
        issuers: ['CN=example.com'],
        errors: [],
      },
    }),
  });
  assert.equal(result.status, 'expiring_soon');
  assert.equal(result.severity, 'critical');
  assert.equal(result.tier, 3);
});

test('自定义预警档位参与判定', () => {
  // 45 天落在 60 天档内、还没到 30 天档
  const result = evaluate({ snapshot: snapshot(45), thresholds: [60, 30] });
  assert.equal(result.tier, 60);
  assert.equal(result.status, 'expiring_soon');
});
