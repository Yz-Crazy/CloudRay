// 文件职责：验证定向 HTTPS 请求的 Host、TLS SNI、证书验证及阶段结果采集。
package httpcheck

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"cloudray/internal/domain"
)

// TestProbePreservesDomainAndVerifiesTLS 验证实际拨号目标是候选 IP，HTTP Host 和 SNI 为原始域名。
func TestProbePreservesDomainAndVerifiesTLS(t *testing.T) {
	certificate, roots := testCertificate(t)
	var observedSNI string
	var observedHost, observedPath string
	candidate := domain.Candidate{IP: netip.MustParseAddr("192.0.2.17")}
	dial := func(_ context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != "192.0.2.17:443" {
			t.Fatalf("定向拨号目标 = %s %s", network, address)
		}
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			secured := tls.Server(server, &tls.Config{
				Certificates: []tls.Certificate{certificate},
				GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
					observedSNI = hello.ServerName
					return nil, nil
				},
			})
			if err := secured.Handshake(); err != nil {
				return
			}
			request, err := http.ReadRequest(bufio.NewReader(secured))
			if err != nil {
				return
			}
			observedHost = request.Host
			observedPath = request.URL.RequestURI()
			_, _ = secured.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\nCF-Ray: abc123-SJC\r\nConnection: close\r\n\r\n"))
		}()
		return client, nil
	}

	result := probe(context.Background(), dial, candidate, "workers.example.test", "/health?ready=1", 1, time.Second, roots)
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("探测结果 = %+v", result)
	}
	if observedSNI != "workers.example.test" || observedHost != "workers.example.test" {
		t.Fatalf("SNI=%q Host=%q", observedSNI, observedHost)
	}
	if observedPath != "/health%3Fready=1" {
		t.Fatalf("请求路径 = %q", observedPath)
	}
	if result.StatusCode == nil || *result.StatusCode != http.StatusOK || result.Colo != "SJC" {
		t.Fatalf("未记录 HTTP/CF-Ray 字段: %+v", result)
	}
	if result.TLS == nil || result.TTFB == nil || result.Total == nil {
		t.Fatalf("阶段耗时缺失: %+v", result)
	}
}

// TestProbeRejectsUntrustedCertificate 验证默认信任库不会接受测试自签证书。
func TestProbeRejectsUntrustedCertificate(t *testing.T) {
	certificate, _ := testCertificate(t)
	dial := func(_ context.Context, _, _ string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			_ = tls.Server(server, &tls.Config{Certificates: []tls.Certificate{certificate}}).Handshake()
		}()
		return client, nil
	}
	result := probe(context.Background(), dial, domain.Candidate{IP: netip.MustParseAddr("192.0.2.10")}, "workers.example.test", "/", 1, time.Second, nil)
	if result.Outcome != OutcomeFailed || !strings.Contains(result.Error, "certificate") {
		t.Fatalf("未信任证书的结果 = %+v", result)
	}
}

// testCertificate 创建仅供测试信任的自签名域名证书。
func testCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成测试私钥: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "workers.example.test"},
		DNSNames:              []string{"workers.example.test"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	if err != nil {
		t.Fatalf("生成测试证书: %v", err)
	}
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})
	certificate, err := tls.X509KeyPair(certificatePEM, keyPEM)
	if err != nil {
		t.Fatalf("解析测试证书: %v", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificatePEM) {
		t.Fatal("无法将测试证书加入测试信任库")
	}
	return certificate, roots
}
