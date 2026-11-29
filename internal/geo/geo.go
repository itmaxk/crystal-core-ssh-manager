// Package geo определяет страну сервера по его IP через публичные geo-сервисы.
//
// Сервисы опрашиваются по очереди, пока один не вернёт код ISO 3166-1 alpha-2.
// Запросы идут только к внешним адресам: приватные и локальные IP не отправляются.
package geo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/text/language"
)

var (
	ErrNotPublic   = errors.New("адрес не является публичным IP")
	ErrUnavailable = errors.New("не удалось определить страну сервера")
)

// Provider — один geo-сервис: URL с подстановкой IP и разбор ответа.
type Provider struct {
	URL   string
	Parse func([]byte) (string, error)
}

// Resolver определяет страну. Поля экспортированы, чтобы тесты подменяли
// провайдеров и DNS, не обращаясь к интернету.
type Resolver struct {
	Providers []Provider
	HTTP      *http.Client
	LookupIP  func(ctx context.Context, host string) ([]net.IP, error)
}

func New() *Resolver {
	return &Resolver{
		Providers: []Provider{
			{URL: "https://api.country.is/%s", Parse: parseCountryIs},
			{URL: "https://ipwho.is/%s?fields=success,country_code", Parse: parseIPWhoIs},
			{URL: "https://ipapi.co/%s/json/", Parse: parseIPApiCo},
		},
		HTTP: &http.Client{Timeout: 5 * time.Second},
		LookupIP: func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		},
	}
}

// ResolveHost определяет страну по IP или доменному имени.
func (r *Resolver) ResolveHost(ctx context.Context, hostname string) (string, error) {
	hostname = strings.TrimSpace(hostname)
	if hostname == "" {
		return "", ErrUnavailable
	}
	if ip := net.ParseIP(strings.Trim(hostname, "[]")); ip != nil {
		return r.ResolveIP(ctx, ip)
	}

	ips, err := r.LookupIP(ctx, hostname)
	if err != nil || len(ips) == 0 {
		return "", ErrUnavailable
	}
	var lastErr error = ErrUnavailable
	for _, ip := range ips {
		code, err := r.ResolveIP(ctx, ip)
		if err == nil {
			return code, nil
		}
		lastErr = err
	}
	return "", lastErr
}

// ResolveIP определяет страну публичного IP.
func (r *Resolver) ResolveIP(ctx context.Context, ip net.IP) (string, error) {
	if !IsPublic(ip) {
		return "", ErrNotPublic
	}
	lastErr := ErrUnavailable
	for _, p := range r.Providers {
		code, err := r.query(ctx, fmt.Sprintf(p.URL, ip.String()), p.Parse)
		if err == nil {
			return code, nil
		}
		lastErr = err
	}
	return "", lastErr
}

func (r *Resolver) query(ctx context.Context, url string, parse func([]byte) (string, error)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", ErrUnavailable
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Crystal-Core-SSH-Manager")
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return "", ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return "", ErrUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", ErrUnavailable
	}
	code, err := parse(body)
	if err != nil {
		return "", err
	}
	code = strings.ToUpper(strings.TrimSpace(code))
	if !ValidCode(code) {
		return "", ErrUnavailable
	}
	return code, nil
}

// Даже среди global unicast есть служебные сети без публичной геолокации,
// в том числе адреса Tailscale/CGNAT (100.64.0.0/10).
var reservedNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001:db8::/32"),
}

func IsPublic(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	addr = addr.Unmap()
	if !ok || !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}
	for _, network := range reservedNetworks {
		if network.Contains(addr) {
			return false
		}
	}
	return true
}

func ValidCode(code string) bool {
	if len(code) != 2 {
		return false
	}
	region, err := language.ParseRegion(code)
	return err == nil && region.IsCountry() && region.String() == code
}

func parseCountryIs(body []byte) (string, error) {
	var v struct {
		Country string `json:"country"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return "", err
	}
	return v.Country, nil
}

func parseIPWhoIs(body []byte) (string, error) {
	var v struct {
		Success     bool   `json:"success"`
		CountryCode string `json:"country_code"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return "", err
	}
	if !v.Success {
		return "", ErrUnavailable
	}
	return v.CountryCode, nil
}

func parseIPApiCo(body []byte) (string, error) {
	var v struct {
		CountryCode string `json:"country_code"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return "", err
	}
	return v.CountryCode, nil
}
