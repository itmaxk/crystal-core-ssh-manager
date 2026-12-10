package app

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"ssh-launcher/internal/db"
	sshsvc "ssh-launcher/internal/ssh"
)

// DiscoveredService — сервис на сервере и предложенный для него туннель.
type DiscoveredService struct {
	Port           int      `json:"port"`
	Name           string   `json:"name"`
	Process        string   `json:"process,omitempty"`
	Bind           string   `json:"bind"`
	Addresses      []string `json:"addresses"`
	RemoteAddr     string   `json:"remote_addr"`
	LocalPort      int      `json:"local_port"`
	IsRDP          bool     `json:"is_rdp"`
	System         bool     `json:"system"`
	Reason         string   `json:"reason,omitempty"`
	ExistingTunnel string   `json:"existing_tunnel,omitempty"`
}

type DiscoveryResult struct {
	OS       string              `json:"os"`
	IsUbuntu bool                `json:"is_ubuntu"`
	Services []DiscoveredService `json:"services"`
}

// DiscoverServices подключается к серверу по ключу, читает слушающие TCP-порты
// (ss -tln) и предлагает локальные туннели к найденным сервисам. Порты чистой
// Ubuntu (SSH, systemd-resolved, CUPS) помечаются как системные.
func (a *App) DiscoverServices(hostID string) (*DiscoveryResult, error) {
	host, privPEM, passphrase, err := a.hostWithKey(hostID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	// ListListeningSockets затирает ключевой материал сам.
	out, err := sshsvc.ListListeningSockets(ctx, sshsvc.DiscoverRequest{
		Hostname:      host.Hostname,
		Port:          host.Port,
		Username:      host.Username,
		PrivateKeyPEM: privPEM,
		Passphrase:    passphrase,
	})
	if err != nil {
		return nil, err
	}
	return a.buildDiscovery(hostID, host.Port, out)
}

func (a *App) buildDiscovery(hostID string, sshPort int, out *sshsvc.DiscoverOutput) (*DiscoveryResult, error) {
	all, err := a.store.Tunnels.ListAll(a.ctx)
	if err != nil {
		return nil, err
	}
	taken := map[int]bool{} // локальные порты, занятые другими туннелями
	existing := map[int]string{}
	for _, t := range all {
		if p := portOfAddr(t.LocalAddr); p > 0 {
			taken[p] = true
		}
		if t.HostID == hostID && t.Direction == string(sshsvc.DirectionLocal) {
			if p := portOfAddr(t.RemoteAddr); p > 0 {
				existing[p] = t.Name
			}
		}
	}

	res := &DiscoveryResult{OS: out.OS, IsUbuntu: strings.Contains(strings.ToLower(out.OS), "ubuntu")}
	for _, s := range sshsvc.ClassifyServices(out.Sockets, sshPort) {
		d := DiscoveredService{
			Port: s.Port, Name: s.Name, Process: s.Process, Bind: s.Bind, Addresses: s.Addresses,
			RemoteAddr: s.RemoteAddr, IsRDP: s.IsRDP, System: s.System, Reason: s.Reason,
			ExistingTunnel: existing[s.Port],
		}
		if d.ExistingTunnel == "" && !d.System {
			d.LocalPort = suggestLocalPort(s.Port, s.IsRDP, taken, localPortFree)
			taken[d.LocalPort] = true
		}
		if d.IsRDP && s.Port != 3389 {
			// Кнопка «RDP» в UI ориентируется на порт 3389.
			d.IsRDP = false
		}
		res.Services = append(res.Services, d)
	}
	return res, nil
}

// suggestLocalPort выбирает локальный порт для туннеля:
//   - RDP → 13389: 3389 на Windows занят собственной службой, а mstsc не
//     подключается к 127.0.0.1:3389;
//   - привилегированные порты (< 1024) → +10000 (80 → 10080);
//   - иначе тот же порт, а если он занят — +10000, затем первый свободный с 20000.
func suggestLocalPort(remotePort int, rdp bool, taken map[int]bool, free func(int) bool) int {
	var candidates []int
	switch {
	case rdp:
		// 13389, 13390, … — чтобы RDP-туннели к разным серверам не делили порт.
		for p := 13389; p < 13400; p++ {
			candidates = append(candidates, p)
		}
		candidates = append(candidates, 23389)
	case remotePort < 1024:
		candidates = []int{remotePort + 10000}
	default:
		candidates = []int{remotePort, remotePort + 10000}
	}
	for _, p := range candidates {
		if p <= 65535 && !taken[p] && free(p) {
			return p
		}
	}
	for p := 20000; p <= 65535; p++ {
		if !taken[p] && free(p) {
			return p
		}
	}
	return 0
}

func localPortFree(port int) bool {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func portOfAddr(addr string) int {
	_, p, err := net.SplitHostPort(sshsvc.NormalizeListenAddr(addr))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// listeningTunnelPorts — локальные порты, которые слушают туннели L и D
// (кроме excludeID): порт → имя туннеля. У R локальный адрес — назначение,
// а не прослушиваемый порт.
func (a *App) listeningTunnelPorts(excludeID string) (map[int]db.Tunnel, error) {
	all, err := a.store.Tunnels.ListAll(a.ctx)
	if err != nil {
		return nil, err
	}
	ports := map[int]db.Tunnel{}
	for _, t := range all {
		if t.ID == excludeID || (t.Direction != "L" && t.Direction != "D") {
			continue
		}
		if p := portOfAddr(t.LocalAddr); p > 0 {
			if _, dup := ports[p]; !dup {
				ports[p] = t
			}
		}
	}
	return ports, nil
}

// SuggestTunnelLocalPort подбирает свободный локальный порт для туннеля к
// remoteAddr: не занятый другими туннелями (кроме excludeID) и программами
// на этом компьютере. RDP (порт 3389) — 13389, 13390, …
func (a *App) SuggestTunnelLocalPort(remoteAddr, excludeID string) (int, error) {
	if err := a.ready(); err != nil {
		return 0, err
	}
	used, err := a.listeningTunnelPorts(excludeID)
	if err != nil {
		return 0, err
	}
	taken := map[int]bool{}
	for p := range used {
		taken[p] = true
	}
	remote := portOfAddr(remoteAddr)
	port := suggestLocalPort(remote, remote == 3389, taken, localPortFree)
	if port == 0 {
		return 0, errors.New("не нашлось свободного локального порта")
	}
	return port, nil
}

// ReassignTunnelLocalPort переносит туннель на свободный локальный порт
// (адрес прослушивания, например 0.0.0.0, сохраняется).
func (a *App) ReassignTunnelLocalPort(tunnelID string) (*db.Tunnel, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	t, err := a.store.Tunnels.GetByID(a.ctx, tunnelID)
	if err != nil {
		return nil, err
	}
	port, err := a.SuggestTunnelLocalPort(t.RemoteAddr, t.ID)
	if err != nil {
		return nil, err
	}
	t.LocalAddr = withPort(t.LocalAddr, port)
	return a.SaveTunnel(*t)
}

// withPort меняет порт в "13389", ":13389" или "0.0.0.0:13389".
func withPort(addr string, port int) string {
	p := strconv.Itoa(port)
	addr = strings.TrimSpace(addr)
	if host, _, err := net.SplitHostPort(addr); err == nil && host != "" {
		return net.JoinHostPort(host, p)
	}
	return p
}
