package alerts

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"time"
)

// SSLStatus holds the latest TLS certificate check result for a domain.
type SSLStatus struct {
	Domain    string `json:"domain"`
	ExpiresAt string `json:"expires_at,omitempty"`
	DaysLeft  int    `json:"days_left"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	CheckedAt int64  `json:"checked_at"`
}

// CheckSSLDomain connects via TLS to domain (defaulting to port 443) and inspects leaf cert expiry.
func CheckSSLDomain(ctx context.Context, domain string, warnDays int, now time.Time) SSLStatus {
	clean := strings.TrimSpace(domain)
	clean = strings.TrimPrefix(clean, "https://")
	clean = strings.TrimPrefix(clean, "http://")
	clean, _, _ = strings.Cut(clean, "/")

	addr := clean
	host := clean
	if h, _, err := net.SplitHostPort(clean); err == nil {
		host = h
	} else {
		addr = net.JoinHostPort(clean, "443")
	}

	status := SSLStatus{
		Domain:    clean,
		CheckedAt: now.UnixMilli(),
	}

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		status.Error = fmt.Sprintf("dial failed: %v", err)
		return status
	}
	defer rawConn.Close()

	tlsConn := tls.Client(rawConn, &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	})
	_ = tlsConn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		status.Error = fmt.Sprintf("tls handshake failed: %v", err)
		return status
	}

	certs := tlsConn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		status.Error = "no peer certificates presented"
		return status
	}

	leaf := certs[0]
	daysLeft := int(leaf.NotAfter.Sub(now).Hours() / 24)
	status.ExpiresAt = leaf.NotAfter.UTC().Format(time.RFC3339)
	status.DaysLeft = daysLeft
	status.OK = daysLeft > warnDays
	return status
}
