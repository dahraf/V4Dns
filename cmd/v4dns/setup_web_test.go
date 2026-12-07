package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dahraf/V4Dns/internal/provider"
)

func TestWebSetupReviewAndConsent(t *testing.T) {
	const host = "127.0.0.1:8765"
	called := 0
	session := &setupWebSession{
		host: host, token: "test-token",
		review: func(_ context.Context, form setupSettings) (browserSetupPlan, error) {
			return browserSetupPlan{config: form.DNSv4, current: "previous"}, nil
		},
		apply: func(plan browserSetupPlan) error {
			called++
			if plan.config != "reviewed" || plan.current != "previous" {
				t.Fatalf("unreviewed settings reached the writer: %+v", plan)
			}
			return nil
		},
	}
	post := func(path, body, origin, authorization string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://"+host+path, strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", authorization)
		response := httptest.NewRecorder()
		session.ServeHTTP(response, req)
		return response
	}
	const auth = "Bearer test-token"
	const origin = "http://" + host
	for _, test := range []struct {
		origin string
		auth   string
		code   int
	}{
		{origin, "", http.StatusUnauthorized},
		{"http://example.test", auth, http.StatusForbidden},
		{origin, auth, http.StatusConflict},
	} {
		got := post("/api/apply", `{"id":"invalid"}`, test.origin, test.auth)
		if got.Code != test.code {
			t.Fatalf("unsafe apply returned %d; expected %d", got.Code, test.code)
		}
	}
	response := post("/api/review", `{"dns_v4":"reviewed"}`, origin, auth)
	var review setupReview
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &review) != nil || review.ID == "" || called != 0 {
		t.Fatalf("review failed or applied changes: %d %s", response.Code, response.Body.String())
	}
	body := `{"id":"` + review.ID + `"}`
	if got := post("/api/apply", body, origin, auth); got.Code != http.StatusOK || called != 1 {
		t.Fatalf("reviewed apply failed: %d %s", got.Code, got.Body.String())
	}
	if got := post("/api/apply", body, origin, auth); got.Code != http.StatusConflict || called != 1 {
		t.Fatalf("review was reusable: %d %s", got.Code, got.Body.String())
	}
}

func TestAdvancedResolvedChoices(t *testing.T) {
	target := "/run/systemd/resolve/stub-resolv.conf"
	for _, settings := range []map[string]string{
		{"DNSStubListener": "tcp"},
		{"DNSStubListenerExtra": "0.0.0.0:1053"},
		{"DNSStubListenerExtra": "127.0.0.1:53"},
		{"Domains": "example.org\nDNS=9.9.9.9"},
		{"ReadEtcHosts": "yes\nDNSSEC=no"},
		{"RefuseRecordTypes": "ANY"},
		{"Unrecognized": "no"},
	} {
		if _, err := renderAdvancedSettings(settings, target, 255); err == nil {
			t.Errorf("unsafe or unsupported setting was accepted: %v", settings)
		}
	}
	got, err := renderAdvancedSettings(map[string]string{
		"Domains": "~example.org", "DNSStubListener": "udp", "RefuseRecordTypes": "any", "Cache": "",
	}, target, 259)
	if want := "Domains=~example.org\nDNSStubListener=udp\nRefuseRecordTypes=ANY\n"; err != nil || got != want {
		t.Fatalf("advanced settings = %q, %v; want %q", got, err, want)
	}
}

func TestBrowserSetupRestoresCurrentOptions(t *testing.T) {
	settings := existingBrowserSettings("[Resolve]\nDNS=2001:4860:4860::8888#dns.google\nFallbackDNS=\nCache=no-negative\nDNSSEC=yes\n",
		provider.ResolvedSecurity{DNSOverTLS: "yes", DNSSEC: "yes"})
	if settings.IPv6 != "on" || settings.DNSv4 != "" || settings.DNSv6 != "2001:4860:4860::8888#dns.google" ||
		settings.Fallback != "none" || settings.Advanced["Cache"] != "no-negative" {
		t.Fatalf("existing setup was not restored: %+v", settings)
	}
}
