package domain_test

import (
	"testing"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/domain"
)

// 本文件是 TypeScript 版 domain__evaluator.test.ts 的逐条移植，
// 14 个用例一一对应：5 个档位判定 + 9 个状态判定。

// testNow 是全部用例固定的判定基准时刻。
//
// TypeScript 版依赖 Date.now()，Go 版把「现在」改成可注入的入参，
// 这里固定成 2026-01-01T00:00:00Z，判定结果才能复现。
var testNow = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// defaultThresholds 默认的到期预警档位（天），与 TypeScript 版一致。
var defaultThresholds = []int{30, 15, 7, 3}

// tierCase 档位判定的一个用例。
type tierCase struct {
	// name 用例名
	name string
	// days 剩余天数
	days float64
	// thresholds 参与判定的档位
	thresholds []int
	// want 期望命中的档位，nil 表示不命中任何档位
	want *int
}

// TestResolveTier 覆盖 TypeScript 版的前 5 个用例：档位判定。
func TestResolveTier(t *testing.T) {
	t.Run("档位判定命中最紧的那一档", func(t *testing.T) {
		cases := []tierCase{
			// 关键回归：以前按降序取首个匹配，档位恒为 30，四级预警退化成一级
			{name: "剩余 29 天", days: 29, thresholds: defaultThresholds, want: intPtr(30)},
			{name: "剩余 20 天", days: 20, thresholds: defaultThresholds, want: intPtr(30)},
			// 16 天还没进入 15 天窗口，仍在 30 天档
			{name: "剩余 16 天", days: 16, thresholds: defaultThresholds, want: intPtr(30)},
			{name: "剩余 15 天", days: 15, thresholds: defaultThresholds, want: intPtr(15)},
			{name: "剩余 12 天", days: 12, thresholds: defaultThresholds, want: intPtr(15)},
			// 8 天还没进入 7 天窗口
			{name: "剩余 8 天", days: 8, thresholds: defaultThresholds, want: intPtr(15)},
			{name: "剩余 7 天", days: 7, thresholds: defaultThresholds, want: intPtr(7)},
			{name: "剩余 5 天", days: 5, thresholds: defaultThresholds, want: intPtr(7)},
			// 4 天还没进入 3 天窗口
			{name: "剩余 4 天", days: 4, thresholds: defaultThresholds, want: intPtr(7)},
			{name: "剩余 3 天", days: 3, thresholds: defaultThresholds, want: intPtr(3)},
			{name: "剩余 2 天", days: 2, thresholds: defaultThresholds, want: intPtr(3)},
			{name: "剩余 0 天", days: 0, thresholds: defaultThresholds, want: intPtr(3)},
		}

		for _, test := range cases {
			t.Run(test.name, func(t *testing.T) {
				got := domain.ResolveTier(test.days, test.thresholds)
				assertTier(t, got, test.want)
			})
		}
	})

	t.Run("档位随剩余天数单调递减", func(t *testing.T) {
		days := []float64{29, 12, 5, 2}
		want := []int{30, 15, 7, 3}

		tiers := make([]int, 0, len(days))
		for _, value := range days {
			tiers = append(tiers, tierValue(domain.ResolveTier(value, defaultThresholds)))
		}

		for index, tier := range tiers {
			if tier != want[index] {
				t.Errorf("剩余 %v 天命中档位 = %d, want %d", days[index], tier, want[index])
			}
		}
		for index := 1; index < len(tiers); index++ {
			if tiers[index] >= tiers[index-1] {
				t.Errorf("档位 %d 应小于 %d", tiers[index], tiers[index-1])
			}
		}
	})

	t.Run("未命中任何档位时返回 null", func(t *testing.T) {
		cases := []tierCase{
			{name: "剩余 31 天", days: 31, thresholds: defaultThresholds, want: nil},
			{name: "剩余 365 天", days: 365, thresholds: defaultThresholds, want: nil},
		}

		for _, test := range cases {
			t.Run(test.name, func(t *testing.T) {
				got := domain.ResolveTier(test.days, test.thresholds)
				if got != nil {
					t.Errorf("ResolveTier(%v) = %d, want nil", test.days, *got)
				}
			})
		}
	})

	t.Run("自定义档位同样按最紧档命中", func(t *testing.T) {
		cases := []tierCase{
			// 25 天还没进入 20 天窗口，命中的是 60 档
			{name: "剩余 25 天", days: 25, thresholds: []int{60, 20}, want: intPtr(60)},
			// 5 天同时落在两个窗口内，取最紧的 20 档
			{name: "剩余 5 天", days: 5, thresholds: []int{60, 20}, want: intPtr(20)},
			{name: "剩余 65 天", days: 65, thresholds: []int{60, 20}, want: nil},
		}

		for _, test := range cases {
			t.Run(test.name, func(t *testing.T) {
				got := domain.ResolveTier(test.days, test.thresholds)
				assertTier(t, got, test.want)
			})
		}
	})

	t.Run("档位不受传入顺序影响", func(t *testing.T) {
		cases := []tierCase{
			{name: "乱序 [3,30,7,15]", days: 12, thresholds: []int{3, 30, 7, 15}, want: intPtr(15)},
			{name: "乱序 [15,30,3,7]", days: 12, thresholds: []int{15, 30, 3, 7}, want: intPtr(15)},
		}

		for _, test := range cases {
			t.Run(test.name, func(t *testing.T) {
				got := domain.ResolveTier(test.days, test.thresholds)
				assertTier(t, got, test.want)
			})
		}
	})
}

// TestEvaluate 覆盖 TypeScript 版第 6、8-14 个用例：状态判定。
func TestEvaluate(t *testing.T) {
	cases := []struct {
		// name 用例名
		name string
		// input 判定输入
		input domain.EvaluationInput
		// wantStatus 期望的主状态
		wantStatus domain.MonitorStatus
		// wantSeverity 期望的严重级别
		wantSeverity domain.Severity
		// wantTier 期望的档位，nil 表示不命中任何档位
		wantTier *int
		// wantDays 期望的剩余天数，nil 表示不输出剩余天数
		wantDays *float64
		// wantIssues 期望的问题列表
		wantIssues []string
	}{
		{
			name: "剩余 12 小时属于 3 天档，严重级别为 critical",
			input: domain.EvaluationInput{
				Snapshot: newSnapshotAt(testNow.Add(12 * time.Hour)),
				Now:      testNow,
			},
			wantStatus:   domain.StatusExpiringSoon,
			wantSeverity: domain.SeverityCritical,
			wantTier:     intPtr(3),
			wantDays:     floatPtr(0),
		},
		{
			name: "证书充足时状态为 healthy",
			input: domain.EvaluationInput{
				Snapshot: newSnapshot(90),
				Now:      testNow,
			},
			wantStatus:   domain.StatusHealthy,
			wantSeverity: domain.SeverityInfo,
			wantTier:     nil,
			wantDays:     floatPtr(90),
		},
		{
			name: "证书已过期时状态为 expired 且级别 critical",
			input: domain.EvaluationInput{
				Snapshot: newSnapshot(-3),
				Now:      testNow,
			},
			wantStatus:   domain.StatusExpired,
			wantSeverity: domain.SeverityCritical,
			wantTier:     nil,
			wantDays:     floatPtr(-3),
		},
		{
			name: "无法连接时状态为 unreachable",
			input: domain.EvaluationInput{
				Snapshot: nil,
				Error:    "连接超时",
				Now:      testNow,
			},
			wantStatus:   domain.StatusUnreachable,
			wantSeverity: domain.SeverityCritical,
			wantTier:     nil,
			wantDays:     nil,
			wantIssues:   []string{"连接超时"},
		},
		{
			name: "证书链不受信时状态为 untrusted_chain",
			input: domain.EvaluationInput{
				Snapshot: withChain(newSnapshot(90), selfSignedChain),
				Now:      testNow,
			},
			wantStatus:   domain.StatusUntrustedChain,
			wantSeverity: domain.SeverityWarning,
			wantTier:     nil,
			wantDays:     floatPtr(90),
		},
		{
			name: "域名不匹配时状态为 hostname_mismatch",
			input: domain.EvaluationInput{
				Snapshot: withChain(newSnapshot(90), mismatchChain),
				Now:      testNow,
			},
			wantStatus:   domain.StatusHostnameMismatch,
			wantSeverity: domain.SeverityCritical,
			wantTier:     nil,
			wantDays:     floatPtr(90),
		},
		{
			name: "紧急问题优先于常驻问题",
			input: domain.EvaluationInput{
				// 既不受信又只剩 2 天：critical 的过期问题应当胜出
				Snapshot: withChain(newSnapshot(2), selfSignedChain),
				Now:      testNow,
			},
			wantStatus:   domain.StatusExpiringSoon,
			wantSeverity: domain.SeverityCritical,
			wantTier:     intPtr(3),
			wantDays:     floatPtr(2),
		},
		{
			name: "自定义预警档位参与判定",
			input: domain.EvaluationInput{
				// 45 天落在 60 天档内、还没到 30 天档
				Snapshot:   newSnapshot(45),
				Thresholds: []int{60, 30},
				Now:        testNow,
			},
			wantStatus:   domain.StatusExpiringSoon,
			wantSeverity: domain.SeverityInfo,
			wantTier:     intPtr(60),
			wantDays:     floatPtr(45),
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			result := domain.Evaluate(test.input)

			if result.Status != test.wantStatus {
				t.Errorf("状态 = %q, want %q", result.Status, test.wantStatus)
			}
			if result.Severity != test.wantSeverity {
				t.Errorf("严重级别 = %q, want %q", result.Severity, test.wantSeverity)
			}
			assertTier(t, result.Tier, test.wantTier)

			if test.wantDays == nil {
				if result.DaysRemaining != nil {
					t.Errorf("剩余天数 = %v, want nil", *result.DaysRemaining)
				}
			} else if result.DaysRemaining == nil {
				t.Errorf("剩余天数 = nil, want %v", *test.wantDays)
			} else if *result.DaysRemaining != *test.wantDays {
				t.Errorf("剩余天数 = %v, want %v", *result.DaysRemaining, *test.wantDays)
			}

			if len(test.wantIssues) == 0 {
				return
			}
			if len(result.Issues) != len(test.wantIssues) {
				t.Fatalf("问题列表 = %v, want %v", result.Issues, test.wantIssues)
			}
			for index, issue := range test.wantIssues {
				if result.Issues[index] != issue {
					t.Errorf("问题[%d] = %q, want %q", index, result.Issues[index], issue)
				}
			}
		})
	}
}

// TestEvaluateSeverityByTier 覆盖 TypeScript 版第 7 个用例：各档位对应的严重级别。
func TestEvaluateSeverityByTier(t *testing.T) {
	cases := []struct {
		// name 用例名
		name string
		// days 剩余天数
		days int
		// wantSeverity 期望的严重级别
		wantSeverity domain.Severity
	}{
		{name: "剩余 29 天", days: 29, wantSeverity: domain.SeverityInfo},
		{name: "剩余 12 天", days: 12, wantSeverity: domain.SeverityWarning},
		{name: "剩余 5 天", days: 5, wantSeverity: domain.SeverityWarning},
		{name: "剩余 2 天", days: 2, wantSeverity: domain.SeverityCritical},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			result := domain.Evaluate(domain.EvaluationInput{
				Snapshot: newSnapshot(test.days),
				Now:      testNow,
			})

			if result.Severity != test.wantSeverity {
				t.Errorf("剩余 %d 天应为 %q, got %q", test.days, test.wantSeverity, result.Severity)
			}
			if result.Status != domain.StatusExpiringSoon {
				t.Errorf("剩余 %d 天状态 = %q, want %q", test.days, result.Status, domain.StatusExpiringSoon)
			}
		})
	}
}

// newSnapshot 造一份可用的证书快照，days 表示距离到期的天数。
func newSnapshot(days int) *domain.CertificateSnapshot {
	return newSnapshotAt(testNow.Add(time.Duration(days) * 24 * time.Hour))
}

// newSnapshotAt 造一份指定到期时刻的证书快照。
func newSnapshotAt(expiresAt time.Time) *domain.CertificateSnapshot {
	expiry := expiresAt.Format(time.RFC3339Nano)
	return &domain.CertificateSnapshot{
		Subject:            "CN=example.com",
		SubjectAltName:     []string{"example.com"},
		Issuer:             "CN=Example CA",
		SerialNumber:       "01",
		ValidFrom:          testNow.Add(-24 * time.Hour).Format(time.RFC3339Nano),
		ValidTo:            expiry,
		ExpiresAt:          expiry,
		Fingerprint256:     "AA:BB:CC",
		KeyAlgorithm:       "RSA",
		KeySize:            intPtr(2048),
		SignatureAlgorithm: stringPtr("SHA256"),
		Protocol:           stringPtr("TLSv1.3"),
		Cipher:             stringPtr("TLS_AES_128_GCM_SHA256"),
		Chain: domain.ChainInfo{
			Length:          3,
			SelfSigned:      false,
			Trusted:         true,
			HostnameMatches: true,
			Subjects:        []string{"CN=example.com"},
			Issuers:         []string{"CN=Example CA"},
			Errors:          []string{},
		},
	}
}

// withChain 复制一份快照并替换证书链结论。
func withChain(snapshot *domain.CertificateSnapshot, chain domain.ChainInfo) *domain.CertificateSnapshot {
	copied := *snapshot
	copied.Chain = chain
	return &copied
}

// selfSignedChain 自签名且不受信的证书链。
var selfSignedChain = domain.ChainInfo{
	Length:          1,
	SelfSigned:      true,
	Trusted:         false,
	HostnameMatches: true,
	Subjects:        []string{"CN=example.com"},
	Issuers:         []string{"CN=example.com"},
	Errors:          []string{},
}

// mismatchChain 域名不匹配的证书链。
var mismatchChain = domain.ChainInfo{
	Length:          3,
	SelfSigned:      false,
	Trusted:         true,
	HostnameMatches: false,
	Subjects:        []string{"CN=other.com"},
	Issuers:         []string{"CN=Example CA"},
	Errors:          []string{},
}

// assertTier 比较档位指针与期望值。
func assertTier(t *testing.T, got *int, want *int) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Errorf("档位 = %d, want nil", *got)
		}
		return
	}
	if got == nil {
		t.Errorf("档位 = nil, want %d", *want)
		return
	}
	if *got != *want {
		t.Errorf("档位 = %d, want %d", *got, *want)
	}
}

// tierValue 取档位指针的值，nil 视为 0。
func tierValue(tier *int) int {
	if tier == nil {
		return 0
	}
	return *tier
}

// TestEvaluateManual 手动到期时间的状态与档位判定。
func TestEvaluateManual(t *testing.T) {
	cases := []struct {
		name     string
		expires  string
		now      time.Time
		status   domain.MonitorStatus
		severity domain.Severity
		tier     int
		days     float64
	}{
		{
			name:     "30 天后到期命中 30 天档",
			expires:  "2026-01-31T00:00:00.000Z",
			status:   domain.StatusExpiringSoon,
			severity: domain.SeverityInfo,
			tier:     30,
			days:     30,
		},
		{
			name:     "10 天后到期命中 15 天档",
			expires:  "2026-01-11T00:00:00.000Z",
			status:   domain.StatusExpiringSoon,
			severity: domain.SeverityWarning,
			tier:     15,
			days:     10,
		},
		{
			name:     "2 天后到期命中 3 天档且为严重",
			expires:  "2026-01-03T00:00:00.000Z",
			status:   domain.StatusExpiringSoon,
			severity: domain.SeverityCritical,
			tier:     3,
			days:     2,
		},
		{
			name:     "已过期判为 expired",
			expires:  "2025-12-30T00:00:00.000Z",
			status:   domain.StatusExpired,
			severity: domain.SeverityCritical,
			days:     -2,
		},
		{
			name:     "超过 30 天判为 healthy",
			expires:  "2026-02-10T00:00:00.000Z",
			status:   domain.StatusHealthy,
			severity: domain.SeverityInfo,
			days:     40,
		},
		{
			name:     "到期日当天中午仍算剩余 0 天",
			expires:  "2026-01-01T00:00:00.000Z",
			now:      testNow.Add(12 * time.Hour),
			status:   domain.StatusExpiringSoon,
			severity: domain.SeverityCritical,
			tier:     3,
			days:     0,
		},
		{
			name:     "到期日次日上午算过期 1 天",
			expires:  "2026-01-01T00:00:00.000Z",
			now:      testNow.Add(36 * time.Hour),
			status:   domain.StatusExpired,
			severity: domain.SeverityCritical,
			days:     -1,
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			now := test.now
			if now.IsZero() {
				now = testNow
			}
			got := domain.EvaluateManual(domain.ManualEvaluationInput{
				ExpiresAt: test.expires,
				Now:       now,
			})
			if got.Status != test.status {
				t.Errorf("status = %s, want %s", got.Status, test.status)
			}
			if got.Severity != test.severity {
				t.Errorf("severity = %s, want %s", got.Severity, test.severity)
			}
			if tierValue(got.Tier) != test.tier {
				t.Errorf("tier = %d, want %d", tierValue(got.Tier), test.tier)
			}
			if got.DaysRemaining == nil || *got.DaysRemaining != test.days {
				t.Errorf("daysRemaining = %v, want %v", got.DaysRemaining, test.days)
			}
			if got.ExpiresAt == nil || *got.ExpiresAt != test.expires {
				t.Errorf("expiresAt = %v, want %s", got.ExpiresAt, test.expires)
			}
			wantIssues := 1
			if test.status == domain.StatusHealthy {
				wantIssues = 0
			}
			if len(got.Issues) != wantIssues {
				t.Errorf("issues 长度 = %d, want %d", len(got.Issues), wantIssues)
			}
		})
	}

	t.Run("非法到期时间兜底为 unreachable", func(t *testing.T) {
		got := domain.EvaluateManual(domain.ManualEvaluationInput{
			ExpiresAt: "not-a-date",
			Now:       testNow,
		})
		if got.Status != domain.StatusUnreachable || got.Severity != domain.SeverityCritical {
			t.Errorf("status/severity = %s/%s, want unreachable/critical", got.Status, got.Severity)
		}
	})
}

// intPtr 返回指向给定值的指针。
func intPtr(value int) *int {
	return &value
}

// stringPtr 返回指向给定字符串的指针。
func stringPtr(value string) *string {
	return &value
}

// floatPtr 返回指向给定浮点值的指针。
func floatPtr(value float64) *float64 {
	return &value
}
