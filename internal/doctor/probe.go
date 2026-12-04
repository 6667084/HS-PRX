package doctor

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"syscall"
	"time"
)

// HealthzTimeout bounds one liveness probe.
const HealthzTimeout = 3 * time.Second

// ProbeHealthz issues GET <baseURL>/healthz without any proxy and succeeds only on HTTP 200 with
// the body "ok". The returned error is a short, user-facing Chinese reason.
func ProbeHealthz(ctx context.Context, baseURL string, timeout time.Duration) error {
	return probeHealthzWith(ctx, &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}, strings.TrimRight(baseURL, "/")+"/healthz", timeout)
}

// ProbePublicHealthz issues GET https://<host>/healthz directly (no proxy) with certificate
// verification, to tell whether the HTTPS reverse proxy in front of the API is ready.
func ProbePublicHealthz(ctx context.Context, host string, timeout time.Duration) (int, error) {
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:             nil,
			DisableKeepAlives: true,
			TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	status, body, err := getWithTimeout(ctx, client, "https://"+host+"/healthz", timeout)
	if err != nil {
		return status, err
	}
	if status != http.StatusOK {
		return status, fmt.Errorf("返回 HTTP %d", status)
	}
	if strings.TrimSpace(body) != "ok" {
		return status, errors.New("响应内容不是 HS-PRX 健康检查（反代可能指向了其他服务）")
	}
	return status, nil
}

func probeHealthzWith(ctx context.Context, client *http.Client, target string, timeout time.Duration) error {
	status, body, err := getWithTimeout(ctx, client, target, timeout)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("%s 返回 HTTP %d", target, status)
	}
	if strings.TrimSpace(body) != "ok" {
		return fmt.Errorf("%s 响应内容异常", target)
	}
	return nil
}

func getWithTimeout(ctx context.Context, client *http.Client, target string, timeout time.Duration) (int, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", errors.New(DescribeNetError(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	return resp.StatusCode, string(raw), nil
}

// ResolveHost looks a hostname up with the default resolver.
func ResolveHost(ctx context.Context, resolver *net.Resolver, host string, timeout time.Duration) ([]string, error) {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	addrs, err := resolver.LookupHost(rctx, host)
	if err != nil {
		return nil, errors.New(DescribeNetError(err))
	}
	sort.Strings(addrs)
	return addrs, nil
}

// DialTCP opens and closes a TCP connection to addr.
func DialTCP(ctx context.Context, addr string, timeout time.Duration) error {
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return errors.New(DescribeNetError(err))
	}
	return conn.Close()
}

// EgressResult is the outcome of ProbeViaProxy.
type EgressResult struct {
	StatusCode int
	Elapsed    time.Duration
	Err        error
	Timeout    bool
}

// OK reports a successful end-to-end request (2xx / 3xx).
func (r EgressResult) OK() bool {
	return r.Err == nil && r.StatusCode >= 200 && r.StatusCode < 400
}

// ProbeViaProxy requests target through the HTTP proxy at proxyAddr, authenticating with
// user/pass when user is not empty. Errors never contain the credentials.
func ProbeViaProxy(ctx context.Context, proxyAddr, user, pass, target string, timeout time.Duration) EgressResult {
	proxyURL := &url.URL{Scheme: "http", Host: proxyAddr}
	if user != "" {
		proxyURL.User = url.UserPassword(user, pass)
	}
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:             http.ProxyURL(proxyURL),
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	start := time.Now()
	status, _, err := getWithTimeout(ctx, client, target, timeout)
	res := EgressResult{StatusCode: status, Elapsed: time.Since(start)}
	if err != nil {
		res.Err = errors.New(Redact(err.Error(), pass, url.QueryEscape(pass), url.PathEscape(pass)))
		res.Timeout = strings.Contains(err.Error(), "超时")
	}
	return res
}

// DescribeNetError shortens common network errors into a readable Chinese reason.
func DescribeNetError(err error) string {
	if err == nil {
		return ""
	}
	var dnsErr *net.DNSError
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || isTimeout(err):
		return "超时"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "连接被拒绝（端口未在监听）"
	case errors.Is(err, context.Canceled):
		return "已取消"
	case errors.As(err, &dnsErr):
		if dnsErr.IsNotFound {
			return "域名不存在（NXDOMAIN）"
		}
		return "DNS 查询失败：" + dnsErr.Err
	}
	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		return "证书校验失败：" + certErr.Err.Error()
	}
	msg := err.Error()
	var uerr *url.Error
	if errors.As(err, &uerr) && uerr.Err != nil {
		msg = uerr.Err.Error()
	}
	return msg
}

func isTimeout(err error) bool {
	var te interface{ Timeout() bool }
	return errors.As(err, &te) && te.Timeout()
}
