package geo

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func testResolver(t *testing.T, handler http.HandlerFunc, lookup func(context.Context, string) ([]net.IP, error)) *Resolver {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &Resolver{
		Providers: []Provider{
			{URL: srv.URL + "/country/%s", Parse: parseCountryIs},
			{URL: srv.URL + "/who/%s", Parse: parseIPWhoIs},
		},
		HTTP:     srv.Client(),
		LookupIP: lookup,
	}
}

func TestResolveFallsBackToSecondProvider(t *testing.T) {
	r := testResolver(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/country/8.8.8.8" {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"country_code":"de"}`))
	}, nil)

	code, err := r.ResolveIP(context.Background(), net.ParseIP("8.8.8.8"))
	if err != nil || code != "DE" {
		t.Fatalf("ResolveIP = %q, %v", code, err)
	}
}

func TestResolveRejectsPrivateAndInvalid(t *testing.T) {
	calls := 0
	r := testResolver(t, func(w http.ResponseWriter, req *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"country":"XX"}`))
	}, nil)

	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "192.168.1.10", "169.254.1.1", "::1", "fe80::1",
		"100.64.0.1", "::ffff:100.127.255.255", "192.0.2.1", "255.255.255.255", "2001:db8::1"} {
		if _, err := r.ResolveIP(context.Background(), net.ParseIP(ip)); !errors.Is(err, ErrNotPublic) {
			t.Errorf("%s: want ErrNotPublic, got %v", ip, err)
		}
	}
	if calls != 0 {
		t.Fatalf("private IP reached geo services (%d calls)", calls)
	}
	if code, err := r.ResolveHost(context.Background(), "127.0.0.1"); err == nil || code != "" {
		t.Fatalf("loopback host = %q, %v", code, err)
	}
	if code, err := r.ResolveHost(context.Background(), "8.8.8.8"); err == nil || code != "" {
		t.Fatalf("unknown country accepted from provider: %q, %v", code, err)
	}
}

func TestResolveHostUsesFirstPublicAddress(t *testing.T) {
	r := testResolver(t, func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte(`{"country":"ES"}`))
	}, func(ctx context.Context, host string) ([]net.IP, error) {
		if host != "example.test" {
			t.Fatalf("lookup host = %q", host)
		}
		return []net.IP{net.ParseIP("10.0.0.5"), net.ParseIP("87.12.34.56")}, nil
	})
	if code, err := r.ResolveHost(context.Background(), "example.test"); err != nil || code != "ES" {
		t.Fatalf("ResolveHost = %q, %v", code, err)
	}
}

func TestResolveFailsWhenProvidersAreDown(t *testing.T) {
	r := testResolver(t, func(w http.ResponseWriter, req *http.Request) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}, nil)
	if code, err := r.ResolveIP(context.Background(), net.ParseIP("8.8.4.4")); err == nil || code != "" {
		t.Fatalf("ResolveIP = %q, %v", code, err)
	}
}
