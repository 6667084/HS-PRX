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

type ConnectionMeta struct {
	Network         string `json:"network"`
	Type            string `json:"type"`
	SourceIP        string `json:"sourceIP"`
	DestinationIP   string `json:"destinationIP"`
	Host            string `json:"host"`
	SourcePort      string `json:"sourcePort"`
	DestinationPort string `json:"destinationPort"`
	ProcessPath     string `json:"processPath"`
}

type ConnectionEntry struct {
	ID          string         `json:"id"`
	Metadata    ConnectionMeta `json:"metadata"`
	Upload      int64          `json:"upload"`
	Download    int64          `json:"download"`
	Start       string         `json:"start"`
	Chains      []string       `json:"chains"`
	Rule        string         `json:"rule"`
	RulePayload string         `json:"rulePayload"`
}

type ConnectionsSnapshot struct {
	DownloadTotal int64             `json:"downloadTotal"`
	UploadTotal   int64             `json:"uploadTotal"`
	Memory        int64             `json:"memory"`
	Connections   []ConnectionEntry `json:"connections"`
}

func (c *ClashClient) GetConnections(ctx context.Context) (ConnectionsSnapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/connections", nil)
	if err != nil {
		return ConnectionsSnapshot{}, err
	}
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return ConnectionsSnapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return ConnectionsSnapshot{}, fmt.Errorf("get connections: HTTP %d: %s", resp.StatusCode, string(body))
	}
	var snap ConnectionsSnapshot
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&snap); err != nil {
		return ConnectionsSnapshot{}, err
	}
	return snap, nil
}
