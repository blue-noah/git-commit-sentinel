package telemetry

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/blue-noah/git-commit-sentinel/internal/config"
)

func init() { register("http", newHTTPSink) }

// httpClient is replaced in tests to trust a test server's certificate.
var httpClient = http.DefaultClient

// UserAgentVersion is set by the command to its version.
var UserAgentVersion = "dev"

type httpSink struct {
	endpoint string
	token    string
}

// newHTTPSink requires an https endpoint; plain http is accepted only for
// a loopback host, where nothing crosses the network (local demos, tests).
func newHTTPSink(src config.Source) (Sink, error) {
	endpoint, err := required(src, KeyHTTPEndpoint)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%s is not a URL", KeyHTTPEndpoint)
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopback(u.Hostname())) {
		return nil, fmt.Errorf("%s must be an https:// URL (http:// only for localhost)", KeyHTTPEndpoint)
	}
	token, _, err := src.Get(KeyHTTPToken)
	if err != nil {
		return nil, err
	}
	return httpSink{endpoint: endpoint, token: strings.TrimSpace(token)}, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s httpSink) Name() string { return "http" }

// Endpoint is shown by doctor.
func (s httpSink) Endpoint() string { return s.endpoint }

func (s httpSink) Send(ctx context.Context, batch []byte, traceparent string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(batch))
	if err != nil {
		return "request not built", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ToolName+"/"+UserAgentVersion)
	req.Header.Set("traceparent", traceparent)
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "no response", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	outcome := fmt.Sprintf("HTTP %d", resp.StatusCode)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return outcome, fmt.Errorf("endpoint answered %s", outcome)
	}
	return outcome, nil
}
