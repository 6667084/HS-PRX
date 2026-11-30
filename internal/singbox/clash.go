package singbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type ClashClient struct {
	baseURL string
	secret  string
	client  *http.Client
}

func NewClashClient(addr, secret string) *ClashClient {
	return &ClashClient{
		baseURL: "http://" + addr,
		secret:  secret,
		client: &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				Proxy: nil, // Never go through system proxy for localhost Clash API.
			},
		},
	}
}

func (c *ClashClient) WaitReady(ctx context.Context) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/proxies", nil)
		if err != nil {
			return err
		}
		if c.secret != "" {
			req.Header.Set("Authorization", "Bearer "+c.secret)
		}
		resp, err := c.client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil
			}
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("wait sing-box clash api ready: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func (c *ClashClient) SelectOutbound(ctx context.Context, groupTag, outboundTag string) error {
	payload, err := json.Marshal(map[string]string{"name": outboundTag})
	if err != nil {
		return err
	}
	endpoint := c.baseURL + "/proxies/" + url.PathEscape(groupTag)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("clash select %s -> %s: %w", groupTag, outboundTag, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("clash select %s -> %s: HTTP %d: %s", groupTag, outboundTag, resp.StatusCode, string(body))
	}
	return nil
}

type ProxyInfo struct {
	Name string   `json:"name"`
	Type string   `json:"type"`
	Now  string   `json:"now"`
	All  []string `json:"all"`
}

func (c *ClashClient) GetProxy(ctx context.Context, tag string) (ProxyInfo, error) {
	endpoint := c.baseURL + "/proxies/" + url.PathEscape(tag)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ProxyInfo{}, err
	}
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return ProxyInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return ProxyInfo{}, fmt.Errorf("get proxy %s: HTTP %d: %s", tag, resp.StatusCode, string(body))
	}
	var info ProxyInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return ProxyInfo{}, err
	}
	return info, nil
}
