package store

import (
	"database/sql"

	"github.com/WMD001/cert-monitor/server/internal/domain"
)

// certificateColumns 证书采集记录的字段顺序，查询与扫描共用。
const certificateColumns = `id, monitor_id, fingerprint256, subject, issuer, serial_number, san,
	valid_from, valid_to, days_remaining, key_algorithm, key_size, signature_algorithm, protocol,
	chain_length, self_signed, chain_trusted, hostname_matches, status, severity, error, fetched_at, chain`

// CertificateInput 一次证书采集记录。
type CertificateInput struct {
	MonitorID          int64
	Fingerprint256     string
	Subject            *string
	Issuer             *string
	SerialNumber       *string
	SAN                *string
	ValidFrom          *string
	ValidTo            *string
	DaysRemaining      *float64
	KeyAlgorithm       *string
	KeySize            *int
	SignatureAlgorithm *string
	Protocol           *string
	ChainLength        *int
	Chain              *string
	SelfSigned         *int
	ChainTrusted       *int
	HostnameMatches    *int
	Status             *domain.MonitorStatus
	Severity           *domain.Severity
	Error              *string
}

// scanCertificate 从一行结果里读出证书记录。
func scanCertificate(rows *sql.Rows) (domain.Certificate, error) {
	var (
		certificate                      domain.Certificate
		subject, issuer, serial, san     sql.NullString
		validFrom, validTo               sql.NullString
		keyAlgorithm, signatureAlgorithm sql.NullString
		protocol, chain, failure         sql.NullString
		status, severity                 sql.NullString
		keySize, chainLength             sql.NullInt64
		selfSigned, chainTrusted         sql.NullInt64
		hostnameMatches                  sql.NullInt64
		daysRemaining                    sql.NullFloat64
	)

	if err := rows.Scan(
		&certificate.ID,
		&certificate.MonitorID,
		&certificate.Fingerprint256,
		&subject,
		&issuer,
		&serial,
		&san,
		&validFrom,
		&validTo,
		&daysRemaining,
		&keyAlgorithm,
		&keySize,
		&signatureAlgorithm,
		&protocol,
		&chainLength,
		&selfSigned,
		&chainTrusted,
		&hostnameMatches,
		&status,
		&severity,
		&failure,
		&certificate.FetchedAt,
		&chain,
	); err != nil {
		return domain.Certificate{}, err
	}

	certificate.Subject = nullString(subject)
	certificate.Issuer = nullString(issuer)
	certificate.SerialNumber = nullString(serial)
	certificate.SAN = nullString(san)
	certificate.ValidFrom = nullString(validFrom)
	certificate.ValidTo = nullString(validTo)
	certificate.KeyAlgorithm = nullString(keyAlgorithm)
	certificate.KeySize = nullInt(keySize)
	certificate.SignatureAlgorithm = nullString(signatureAlgorithm)
	certificate.Protocol = nullString(protocol)
	certificate.ChainLength = nullInt(chainLength)
	certificate.Chain = nullString(chain)
	certificate.SelfSigned = nullInt(selfSigned)
	certificate.ChainTrusted = nullInt(chainTrusted)
	certificate.HostnameMatches = nullInt(hostnameMatches)
	certificate.Status = nullStatus(status)
	certificate.Severity = nullSeverity(severity)
	certificate.Error = nullString(failure)
	certificate.DaysRemaining = nullFloat(daysRemaining)

	return certificate, nil
}

// InsertCertificate 写入一条证书采集记录。
func InsertCertificate(ex Execer, input CertificateInput) (int64, error) {
	return Insert(ex, `INSERT INTO certificates (
       monitor_id, fingerprint256, subject, issuer, serial_number, san,
       valid_from, valid_to, days_remaining, key_algorithm, key_size,
       signature_algorithm, protocol, chain_length, chain, self_signed,
       chain_trusted, hostname_matches, status, severity, error, fetched_at
     ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		input.MonitorID,
		input.Fingerprint256,
		input.Subject,
		input.Issuer,
		input.SerialNumber,
		input.SAN,
		input.ValidFrom,
		input.ValidTo,
		input.DaysRemaining,
		input.KeyAlgorithm,
		input.KeySize,
		input.SignatureAlgorithm,
		input.Protocol,
		input.ChainLength,
		input.Chain,
		input.SelfSigned,
		input.ChainTrusted,
		input.HostnameMatches,
		statusArg(input.Status),
		severityArg(input.Severity),
		input.Error,
		NowISO(),
	)
}

// ListCertificates 列出某个监控项最近的证书采集记录。
func ListCertificates(ex Execer, monitorID int64, limit int) ([]domain.Certificate, error) {
	rows, err := ex.Query(`SELECT `+certificateColumns+` FROM certificates
      WHERE monitor_id = ? ORDER BY fetched_at DESC, id DESC LIMIT ?`, monitorID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	certificates := []domain.Certificate{}
	for rows.Next() {
		certificate, err := scanCertificate(rows)
		if err != nil {
			return nil, err
		}
		certificates = append(certificates, certificate)
	}
	return certificates, rows.Err()
}

// GetLatestCertificate 取某个监控项最近一次证书采集记录。
func GetLatestCertificate(ex Execer, monitorID int64) (*domain.Certificate, error) {
	rows, err := ex.Query(`SELECT `+certificateColumns+` FROM certificates
      WHERE monitor_id = ? ORDER BY fetched_at DESC, id DESC LIMIT 1`, monitorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, rows.Err()
	}
	certificate, err := scanCertificate(rows)
	if err != nil {
		return nil, err
	}
	return &certificate, nil
}
