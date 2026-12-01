package geoip

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	SourceExit   = "exit"
	SourceServer = "server"

	ExitTTL   = 6 * time.Hour
	ServerTTL = 15 * time.Minute

	cacheFileName = "geoip-cache.json"
)

// Info describes the resolved geographic location for a proxy node's exit or server IP.
type Info struct {
	IP          string    `json:"ip,omitempty"`
	CountryCode string    `json:"country_code,omitempty"`
	CountryName string    `json:"country_name,omitempty"`
	Flag        string    `json:"flag,omitempty"`
	Source      string    `json:"source,omitempty"` // "exit" | "server"
	ServerKey   string    `json:"server_key,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
}

// ByteCounter records bytes transferred during GeoIP lookups so traffic stats can exclude them.
type ByteCounter func(up, down int64)

// CountryFlag converts an ISO 3166-1 alpha-2 country code (e.g., "US", "JP", "HK")
// into its corresponding Unicode flag emoji (e.g., "🇺🇸", "🇯🇵", "🇭🇰").
// Returns empty string for invalid or synthetic codes.
func CountryFlag(code string) string {
	c := NormalizeCountryCode(code)
	if c == "" {
		return ""
	}
	r0 := rune(0x1F1E6 + int(c[0]-'A'))
	r1 := rune(0x1F1E6 + int(c[1]-'A'))
	return string([]rune{r0, r1})
}

// NormalizeCountryCode validates and uppercases a 2-letter ISO country code.
func NormalizeCountryCode(code string) string {
	c := strings.ToUpper(strings.TrimSpace(code))
	if c == "UK" {
		c = "GB"
	}
	if len(c) != 2 {
		return ""
	}
	if c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
		return ""
	}
	// Exclude reserved / unknown / Tor / private placeholders.
	switch c {
	case "XX", "ZZ", "T1", "A1", "A2", "O1":
		return ""
	}
	return c
}

// CountryNameZH returns the Simplified Chinese display name for a 2-letter country/region code.
func CountryNameZH(code string) string {
	c := NormalizeCountryCode(code)
	if c == "" {
		return ""
	}
	if name, ok := countryNamesZH[c]; ok {
		return name
	}
	return c
}

var countryNamesZH = map[string]string{
	"US": "美国",
	"JP": "日本",
	"HK": "中国香港",
	"TW": "中国台湾",
	"MO": "中国澳门",
	"SG": "新加坡",
	"KR": "韩国",
	"GB": "英国",
	"DE": "德国",
	"FR": "法国",
	"NL": "荷兰",
	"CA": "加拿大",
	"AU": "澳大利亚",
	"CN": "中国大陆",
	"IN": "印度",
	"RU": "俄罗斯",
	"CH": "瑞士",
	"SE": "瑞典",
	"NO": "挪威",
	"FI": "芬兰",
	"DK": "丹麦",
	"IE": "爱尔兰",
	"ES": "西班牙",
	"IT": "意大利",
	"PT": "葡萄牙",
	"PL": "波兰",
	"TR": "土耳其",
	"AE": "阿联酋",
	"BR": "巴西",
	"MX": "墨西哥",
	"AR": "阿根廷",
	"CL": "智利",
	"CO": "哥伦比亚",
	"PE": "秘鲁",
	"ZA": "南非",
	"MY": "马来西亚",
	"TH": "泰国",
	"VN": "越南",
	"PH": "菲律宾",
	"ID": "印度尼西亚",
	"NZ": "新西兰",
	"IL": "以色列",
	"UA": "乌克兰",
	"AT": "奥地利",
	"BE": "比利时",
	"CZ": "捷克",
	"RO": "罗马尼亚",
	"HU": "匈牙利",
	"BG": "保加利亚",
	"GR": "希腊",
	"LU": "卢森堡",
	"IS": "冰岛",
	"EE": "爱沙尼亚",
	"LV": "拉脱维亚",
	"LT": "立陶宛",
	"SK": "斯洛伐克",
	"SI": "斯洛文尼亚",
	"HR": "克罗地亚",
	"RS": "塞尔维亚",
	"MD": "摩尔多瓦",
	"KZ": "哈萨克斯坦",
	"AM": "亚美尼亚",
	"GE": "格鲁吉亚",
	"SA": "沙特阿拉伯",
	"QA": "卡塔尔",
	"KW": "科威特",
	"BH": "巴林",
	"OM": "阿曼",
	"EG": "埃及",
	"NG": "尼日利亚",
	"KE": "肯尼亚",
	"PA": "巴拿马",
	"PK": "巴基斯坦",
	"BD": "孟加拉国",
	"KH": "柬埔寨",
	"MM": "缅甸",
	"LA": "老挝",
	"MN": "蒙古",
	"CY": "塞浦路斯",
	"MT": "马耳他",
	"BY": "白俄罗斯",
	"UZ": "乌兹别克斯坦",
	"NP": "尼泊尔",
	"LK": "斯里兰卡",
}

// Endpoint describes a GeoIP HTTP API endpoint.
type Endpoint struct {
	URL    string
	Format string // "country_is" | "cf_trace" | "ipwho" | "ip_api"
}

var (
	// DefaultExitEndpoints are queried through the proxy node to discover its actual egress IP & country.
	DefaultExitEndpoints = []Endpoint{
		{URL: "https://api.country.is/", Format: "country_is"},
		{URL: "https://www.cloudflare.com/cdn-cgi/trace", Format: "cf_trace"},
		{URL: "https://ipwho.is/", Format: "ipwho"},
		{URL: "http://ip-api.com/json/?fields=status,countryCode,query", Format: "ip_api"},
	}

	// DefaultIPLookupTemplates are queried directly when looking up a node server's resolved IP.
	DefaultIPLookupTemplates = []Endpoint{
		{URL: "https://api.country.is/%s", Format: "country_is"},
		{URL: "https://ipwho.is/%s", Format: "ipwho"},
		{URL: "http://ip-api.com/json/%s?fields=status,countryCode,query", Format: "ip_api"},
	}
)

// LookupViaProxy determines the real egress IP and country of a proxy node by routing
// lightweight requests through proxyURL.
func LookupViaProxy(ctx context.Context, proxyURL *url.URL, timeout time.Duration, counter ByteCounter) (Info, error) {
	return lookupEndpoints(ctx, proxyURL, DefaultExitEndpoints, SourceExit, timeout, counter)
}

// LookupServerHost resolves a node's server host/IP and determines its country via direct lookup.
func LookupServerHost(ctx context.Context, server string, timeout time.Duration) (Info, error) {
	host := strings.TrimSpace(strings.Trim(server, "[]"))
	if host == "" {
		return Info{}, errors.New("服务器地址为空")
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	var ipStr string
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if !isPublicAddr(addr) {
			return Info{}, errors.New("私有或本地地址无公网归属地")
		}
		ipStr = addr.String()
	} else {
		resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		addrs, err := net.DefaultResolver.LookupNetIP(resolveCtx, "ip", host)
		cancel()
		if err != nil || len(addrs) == 0 {
			return Info{}, fmt.Errorf("无法解析节点服务器地址 %s", host)
		}
		// Prefer public IPv4 first, then public IPv6.
		for _, a := range addrs {
			a = a.Unmap()
			if a.Is4() && isPublicAddr(a) {
				ipStr = a.String()
				break
			}
		}
		if ipStr == "" {
			for _, a := range addrs {
				a = a.Unmap()
				if isPublicAddr(a) {
					ipStr = a.String()
					break
				}
			}
		}
		if ipStr == "" {
			return Info{}, errors.New("节点解析结果均为私有地址")
		}
	}

	eps := make([]Endpoint, 0, len(DefaultIPLookupTemplates))
	for _, tpl := range DefaultIPLookupTemplates {
		eps = append(eps, Endpoint{
			URL:    fmt.Sprintf(tpl.URL, url.PathEscape(ipStr)),
			Format: tpl.Format,
		})
	}
	info, err := lookupEndpoints(ctx, nil, eps, SourceServer, timeout, nil)
	if err == nil && info.IP == "" {
		info.IP = ipStr
	}
	return info, err
}

func isPublicAddr(a netip.Addr) bool {
	if !a.IsValid() {
		return false
	}
	if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	return true
}

func lookupEndpoints(ctx context.Context, proxyURL *url.URL, endpoints []Endpoint, source string, timeout time.Duration, counter ByteCounter) (Info, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	perAttempt := timeout
	if perAttempt > 4*time.Second {
		perAttempt = 4 * time.Second
	}

	var lastErr error
	for _, ep := range endpoints {
		if ctx.Err() != nil {
			return Info{}, ctx.Err()
		}
		info, err := querySingleEndpoint(ctx, proxyURL, ep, source, perAttempt, counter)
		if err == nil && info.CountryCode != "" {
			return info, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("未能识别节点归属地")
	}
	return Info{}, lastErr
}

func querySingleEndpoint(ctx context.Context, proxyURL *url.URL, ep Endpoint, source string, timeout time.Duration, counter ByteCounter) (Info, error) {
	tr := &http.Transport{
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     false,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
	}
	if proxyURL != nil {
		tr.Proxy = http.ProxyURL(proxyURL)
	}
	defer tr.CloseIdleConnections()

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, ep.URL, nil)
	if err != nil {
		return Info{}, err
	}
	req.Header.Set("User-Agent", "HS-PRX-GeoIP/1.7")
	req.Header.Set("Accept", "application/json, text/plain")

	if counter != nil {
		counter(192, 0)
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
	resp, err := client.Do(req)
	if err != nil {
		return Info{}, err
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	_ = resp.Body.Close()
	if counter != nil {
		counter(0, int64(len(body))+256)
	}
	if readErr != nil {
		return Info{}, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Info{}, fmt.Errorf("GeoIP 服务返回 HTTP %d", resp.StatusCode)
	}

	ip, code, err := ParseGeoResponse(ep.Format, body)
	if err != nil {
		return Info{}, err
	}
	norm := NormalizeCountryCode(code)
	if norm == "" {
		return Info{}, fmt.Errorf("无效国家代码 %q", code)
	}
	return Info{
		IP:          strings.TrimSpace(ip),
		CountryCode: norm,
		CountryName: CountryNameZH(norm),
		Flag:        CountryFlag(norm),
		Source:      source,
		UpdatedAt:   time.Now(),
	}, nil
}

// ParseGeoResponse extracts (ip, countryCode) from supported lightweight GeoIP response formats.
func ParseGeoResponse(format string, body []byte) (string, string, error) {
	switch format {
	case "country_is":
		var payload struct {
			IP      string `json:"ip"`
			Country string `json:"country"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return "", "", err
		}
		return payload.IP, payload.Country, nil

	case "cf_trace":
		var ip, loc string
		for _, line := range strings.Split(string(body), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok {
				continue
			}
			switch k {
			case "ip":
				ip = strings.TrimSpace(v)
			case "loc":
				loc = strings.TrimSpace(v)
			}
		}
		if loc == "" {
			return "", "", errors.New("cdn-cgi/trace 缺少 loc 字段")
		}
		return ip, loc, nil

	case "ipwho":
		var payload struct {
			Success     bool   `json:"success"`
			IP          string `json:"ip"`
			CountryCode string `json:"country_code"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return "", "", err
		}
		if !payload.Success || payload.CountryCode == "" {
			return "", "", errors.New("ipwho.is 返回未成功")
		}
		return payload.IP, payload.CountryCode, nil

	case "ip_api":
		var payload struct {
			Status      string `json:"status"`
			CountryCode string `json:"countryCode"`
			Query       string `json:"query"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return "", "", err
		}
		if payload.Status != "success" || payload.CountryCode == "" {
			return "", "", errors.New("ip-api 返回未成功")
		}
		return payload.Query, payload.CountryCode, nil

	default:
		return "", "", fmt.Errorf("未知 GeoIP 格式 %q", format)
	}
}

// Cache persists per-node GeoIP records to <DataDir>/geoip-cache.json with 0600 permissions.
type Cache struct {
	mu      sync.RWMutex
	path    string
	entries map[string]Info
}

// NewCache loads an existing GeoIP cache from dataDir (or creates an empty cache in memory).
func NewCache(dataDir string) *Cache {
	c := &Cache{
		entries: map[string]Info{},
	}
	if strings.TrimSpace(dataDir) != "" {
		c.path = filepath.Join(dataDir, cacheFileName)
		c.load()
	}
	return c
}

func (c *Cache) load() {
	if c.path == "" {
		return
	}
	data, err := os.ReadFile(c.path)
	if err != nil {
		return
	}
	var disk map[string]Info
	if err := json.Unmarshal(data, &disk); err != nil {
		return
	}
	for id, info := range disk {
		if norm := NormalizeCountryCode(info.CountryCode); norm != "" {
			info.CountryCode = norm
			info.Flag = CountryFlag(norm)
			if info.CountryName == "" {
				info.CountryName = CountryNameZH(norm)
			}
			c.entries[id] = info
		}
	}
}

func (c *Cache) saveLocked() {
	if c.path == "" {
		return
	}
	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	data, err := json.MarshalIndent(c.entries, "", "  ")
	if err != nil {
		return
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".geoip-tmp-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		return
	}
	if err := os.Rename(tmpName, c.path); err != nil {
		return
	}
	ok = true
}

// Get returns a cached Info for nodeID if its serverKey matches.
func (c *Cache) Get(nodeID, serverKey string) (Info, bool) {
	if c == nil {
		return Info{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	info, ok := c.entries[nodeID]
	if !ok {
		return Info{}, false
	}
	if serverKey != "" && info.ServerKey != "" && info.ServerKey != serverKey {
		return Info{}, false
	}
	return info, true
}

// IsFresh reports whether a cached entry is still fresh enough to skip re-querying.
func IsFresh(info Info, wantExit bool) bool {
	if info.CountryCode == "" || info.UpdatedAt.IsZero() {
		return false
	}
	age := time.Since(info.UpdatedAt)
	if info.Source == SourceExit {
		return age < ExitTTL
	}
	if wantExit {
		// Upgrade server-IP fallback to real exit IP once proxy is healthy (with a short backoff to avoid hammering).
		return age < 2*time.Minute
	}
	return age < ServerTTL
}

// Put stores an entry and persists atomically to disk.
func (c *Cache) Put(nodeID string, info Info) {
	if c == nil || nodeID == "" {
		return
	}
	if norm := NormalizeCountryCode(info.CountryCode); norm != "" {
		info.CountryCode = norm
		info.Flag = CountryFlag(norm)
		info.CountryName = CountryNameZH(norm)
	}
	if info.UpdatedAt.IsZero() {
		info.UpdatedAt = time.Now()
	}
	c.mu.Lock()
	c.entries[nodeID] = info
	c.saveLocked()
	c.mu.Unlock()
}

// Prune drops entries for deleted nodes.
func (c *Cache) Prune(validIDs map[string]struct{}) {
	if c == nil {
		return
	}
	c.mu.Lock()
	changed := false
	for id := range c.entries {
		if _, ok := validIDs[id]; !ok {
			delete(c.entries, id)
			changed = true
		}
	}
	if changed {
		c.saveLocked()
	}
	c.mu.Unlock()
}
