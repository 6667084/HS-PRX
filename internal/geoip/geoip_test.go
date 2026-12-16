package geoip

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCountryFlagAndName(t *testing.T) {
	cases := []struct {
		in   string
		flag string
		name string
	}{
		{"us", "🇺🇸", "美国"},
		{"JP", "🇯🇵", "日本"},
		{"hk", "🇭🇰", "中国香港"},
		{"tw", "🇹🇼", "中国台湾"},
		{"SG", "🇸🇬", "新加坡"},
		{"UK", "🇬🇧", "英国"},
		{"DE", "🇩🇪", "德国"},
		{"XK", "🇽🇰", "科索沃"},
		{"QQ", "", ""},
		{"XX", "", ""},
		{"", "", ""},
		{"123", "", ""},
	}
	for _, tc := range cases {
		if got := CountryFlag(tc.in); got != tc.flag {
			t.Errorf("CountryFlag(%q) = %q, want %q", tc.in, got, tc.flag)
		}
		if got := CountryNameZH(tc.in); got != tc.name {
			t.Errorf("CountryNameZH(%q) = %q, want %q", tc.in, got, tc.name)
		}
	}
}

func TestParseGeoResponse(t *testing.T) {
	ip, code, err := ParseGeoResponse("country_is", []byte(`{"ip":"1.2.3.4","country":"JP"}`))
	if err != nil || ip != "1.2.3.4" || code != "JP" {
		t.Fatalf("country_is failed: ip=%q code=%q err=%v", ip, code, err)
	}

	ip, code, err = ParseGeoResponse("cf_trace", []byte("fl=12f34\nip=8.8.8.8\nts=1700000\nloc=US\n"))
	if err != nil || ip != "8.8.8.8" || code != "US" {
		t.Fatalf("cf_trace failed: ip=%q code=%q err=%v", ip, code, err)
	}

	ip, code, err = ParseGeoResponse("ipwho", []byte(`{"success":true,"ip":"9.9.9.9","country_code":"CH"}`))
	if err != nil || ip != "9.9.9.9" || code != "CH" {
		t.Fatalf("ipwho failed: ip=%q code=%q err=%v", ip, code, err)
	}

	ip, code, err = ParseGeoResponse("ip_api", []byte(`{"status":"success","countryCode":"SG","query":"5.6.7.8"}`))
	if err != nil || ip != "5.6.7.8" || code != "SG" {
		t.Fatalf("ip_api failed: ip=%q code=%q err=%v", ip, code, err)
	}
}

func TestLookupEndpointsFallback(t *testing.T) {
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream down", http.StatusBadGateway)
	}))
	defer badSrv.Close()

	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ip=203.0.113.5\nloc=HK\n"))
	}))
	defer goodSrv.Close()

	var upB, downB int64
	info, err := lookupEndpoints(context.Background(), nil, []Endpoint{
		{URL: badSrv.URL, Format: "country_is"},
		{URL: goodSrv.URL, Format: "cf_trace"},
	}, SourceExit, 3*time.Second, func(up, down int64) {
		upB += up
		downB += down
	})
	if err != nil {
		t.Fatalf("lookupEndpoints failed: %v", err)
	}
	if info.CountryCode != "HK" || info.Flag != "🇭🇰" || info.CountryName != "中国香港" || info.IP != "203.0.113.5" || info.Source != SourceExit {
		t.Fatalf("unexpected info: %+v", info)
	}
	if upB == 0 || downB == 0 {
		t.Fatalf("expected byte counter to be invoked, got up=%d down=%d", upB, downB)
	}
}

func TestCachePersistenceAndInvalidation(t *testing.T) {
	dir := t.TempDir()
	c := NewCache(dir)
	c.Put("node-1", Info{
		IP:          "198.51.100.1",
		CountryCode: "jp",
		Source:      SourceExit,
		ServerKey:   "jp.example.com:443",
		UpdatedAt:   time.Now(),
	})

	fi, err := os.Stat(filepath.Join(dir, cacheFileName))
	if err != nil {
		t.Fatalf("cache file missing: %v", err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", fi.Mode().Perm())
	}

	c2 := NewCache(dir)
	got, ok := c2.Get("node-1", "jp.example.com:443")
	if !ok || got.CountryCode != "JP" || got.Flag != "🇯🇵" || got.CountryName != "日本" {
		t.Fatalf("cache reload mismatch: ok=%v got=%+v", ok, got)
	}
	if _, ok := c2.Get("node-1", "us.example.com:443"); ok {
		t.Fatalf("expected server key mismatch to invalidate cache")
	}

	c2.Prune(map[string]struct{}{})
	if _, ok := c2.Get("node-1", "jp.example.com:443"); ok {
		t.Fatalf("expected pruned entry to be removed")
	}
}

func TestCountryCatalogAndManualInfo(t *testing.T) {
	cat := CountryCatalog()
	if len(cat) < 200 {
		t.Fatalf("expected comprehensive ISO country catalog (>=200 entries), got %d", len(cat))
	}
	// Popular regions should appear first.
	if !cat[0].Popular || cat[0].Flag == "" || cat[0].NameZH == "" || cat[0].NameEN == "" {
		t.Fatalf("unexpected first catalog entry: %+v", cat[0])
	}

	info, ok := ManualInfo("uk")
	if !ok || info.CountryCode != "GB" || info.Flag != "🇬🇧" || info.CountryName != "英国" || info.Source != SourceManual {
		t.Fatalf("unexpected ManualInfo(uk): ok=%v info=%+v", ok, info)
	}
	infoTW, okTW := ManualInfo("tw")
	if !okTW || infoTW.CountryCode != "TW" || infoTW.Flag != "🇹🇼" || infoTW.CountryName != "中国台湾" || infoTW.Source != SourceManual {
		t.Fatalf("unexpected ManualInfo(tw): ok=%v info=%+v", okTW, infoTW)
	}
	if _, ok := ManualInfo("XX"); ok {
		t.Fatalf("expected reserved code XX to be rejected")
	}
}
