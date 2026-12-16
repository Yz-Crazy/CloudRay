// 文件职责：通过指定 IPv4 地址执行保留原域名 SNI 和证书校验的 HTTPS 探测。
package httpcheck

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"time"

	"cloudray/internal/domain"
)

const (
	// OutcomeSuccess 表示 TLS 验证完成且收到 HTTP 响应。
	OutcomeSuccess = "success"
	// OutcomeFailed 表示探测失败。
	OutcomeFailed = "failed"
	// OutcomeTimeout 表示探测因超时结束。
	OutcomeTimeout = "timeout"
	// OutcomeCanceled 表示探测因调用方取消而结束。
	OutcomeCanceled = "canceled"
)

// Probe 对候选 IPv4 执行一次 HTTPS 请求，URL 主机名保留目标域名。
func Probe(ctx context.Context, dial DialContextFunc, candidate domain.Candidate, targetDomain, testPath string, round int, timeout time.Duration) domain.ProbeResult {
	return probe(ctx, dial, candidate, targetDomain, testPath, round, timeout, nil)
}

// DialContextFunc 定义用于定向连接和隔离测试的拨号函数。
type DialContextFunc func(context.Context, string, string) (net.Conn, error)

// probe 执行单次请求；roots 仅用于隔离测试，不会关闭或跳过 TLS 验证。
func probe(ctx context.Context, dial DialContextFunc, candidate domain.Candidate, targetDomain, testPath string, round int, timeout time.Duration, roots *x509.CertPool) domain.ProbeResult {
	started := time.Now()
	result := domain.ProbeResult{
		Candidate: candidate,
		Domain:    targetDomain,
		Round:     round,
		Outcome:   OutcomeFailed,
	}
	finish := func() domain.ProbeResult {
		total := time.Since(started)
		result.Total = &total
		result.TestedAt = time.Now()
		return result
	}
	if !candidate.IP.IsValid() || !candidate.IP.Is4() || targetDomain == "" || testPath == "" || testPath[0] != '/' || timeout <= 0 {
		result.Error = "HTTPS 探测参数无效"
		return finish()
	}
	if dial == nil {
		dialer := &net.Dialer{}
		dial = dialer.DialContext
	}
	requestContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var tcpDuration, tlsDuration, ttfbDuration *time.Duration
	var tcpStarted, tlsStarted time.Time
	trace := &httptrace.ClientTrace{
		ConnectStart: func(_, _ string) { tcpStarted = time.Now() },
		ConnectDone: func(_, _ string, err error) {
			if err == nil {
				duration := time.Since(tcpStarted)
				tcpDuration = &duration
			}
		},
		TLSHandshakeStart: func() { tlsStarted = time.Now() },
		TLSHandshakeDone: func(_ tls.ConnectionState, _ error) {
			duration := time.Since(tlsStarted)
			tlsDuration = &duration
		},
		GotFirstResponseByte: func() {
			duration := time.Since(started)
			ttfbDuration = &duration
		},
	}
	requestContext = httptrace.WithClientTrace(requestContext, trace)
	address := net.JoinHostPort(candidate.IP.String(), "443")
	transport := &http.Transport{
		DialContext: func(dialContext context.Context, network, requestedAddress string) (net.Conn, error) {
			requestedHost, requestedPort, err := net.SplitHostPort(requestedAddress)
			if err != nil || requestedPort != "443" || !strings.EqualFold(strings.TrimSuffix(requestedHost, "."), targetDomain) {
				return nil, fmt.Errorf("HTTPS Transport 请求了非预期目标 %q", requestedAddress)
			}
			return dial(dialContext, network, address)
		},
		TLSClientConfig:   &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true,
		ForceAttemptHTTP2: false,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	requestURL := url.URL{Scheme: "https", Host: targetDomain, Path: testPath}
	request, err := http.NewRequestWithContext(requestContext, http.MethodGet, requestURL.String(), nil)
	if err != nil {
		result.Error = err.Error()
		return finish()
	}
	response, err := client.Do(request)
	result.TCP = tcpDuration
	result.TLS = tlsDuration
	result.TTFB = ttfbDuration
	if err != nil {
		result.Error = err.Error()
		result.Outcome = classifyError(ctx, requestContext, err)
		return finish()
	}
	defer response.Body.Close()
	result.Outcome = OutcomeSuccess
	statusCode := response.StatusCode
	result.StatusCode = &statusCode
	result.CFRay = response.Header.Get("CF-Ray")
	if separator := strings.LastIndex(result.CFRay, "-"); separator >= 0 && separator < len(result.CFRay)-1 {
		result.Colo = result.CFRay[separator+1:]
	}
	if _, err := io.Copy(io.Discard, io.LimitReader(response.Body, 64*1024)); err != nil {
		result.Error = fmt.Sprintf("读取 HTTPS 响应: %v", err)
	}
	return finish()
}

// classifyError 将网络错误区分为取消、超时和普通失败。
func classifyError(parent, request context.Context, err error) string {
	if errors.Is(parent.Err(), context.Canceled) {
		return OutcomeCanceled
	}
	var networkError net.Error
	if errors.Is(request.Err(), context.DeadlineExceeded) || errors.As(err, &networkError) && networkError.Timeout() {
		return OutcomeTimeout
	}
	if errors.Is(err, context.Canceled) {
		return OutcomeCanceled
	}
	return OutcomeFailed
}
