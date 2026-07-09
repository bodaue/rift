package core

import (
	"context"
	stdjson "encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	singjson "github.com/sagernet/sing/common/json"

	"github.com/bodaue/rift/internal/config"
	"github.com/bodaue/rift/internal/store"
)

const (
	TunInterfaceName = "rift0"
	ClashController  = "127.0.0.1:9595"
	ClashSecret      = "rift-local-9f3a2b"
)

type SingTunnel struct {
	socksPort int
	dir       string

	mu       sync.Mutex
	instance *box.Box
}

func NewSing(socksPort int, dir string) *SingTunnel {
	if socksPort == 0 {
		socksPort = 1080
	}
	return &SingTunnel{socksPort: socksPort, dir: dir}
}

func (t *SingTunnel) Start(_ context.Context, p *config.Profile, s store.Settings) error {
	if p == nil || p.Server == "" || p.UUID == "" || p.Port == 0 {
		return fmt.Errorf("неполный профиль: нужны server, uuid и port")
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	mode := "proxy"
	if s.TunEnabled {
		mode = "tun"
	}
	// drop a stale core log (may be root-owned from a prior run) so the logger can open it
	_ = os.Remove(filepath.Join(t.dir, "core-"+mode+".log"))
	cfg, err := buildConfig(p, mode, t.socksPort, s, t.dir)
	if err != nil {
		return fmt.Errorf("сборка конфига: %w", err)
	}

	ctx := include.Context(context.Background())
	opts, err := singjson.UnmarshalExtendedContext[option.Options](ctx, cfg)
	if err != nil {
		return fmt.Errorf("разбор конфига sing-box: %w", err)
	}

	instance, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		return fmt.Errorf("создание sing-box: %w", err)
	}

	if t.instance != nil {
		_ = t.instance.Close()
		t.instance = nil
	}
	// On reconnect the kernel frees rift0 asynchronously; wait for it to disappear,
	// otherwise TUNSETIFF fails with "device or resource busy".
	if mode == "tun" {
		waitInterfaceGone(TunInterfaceName, 5*time.Second)
	}
	if err := instance.Start(); err != nil {
		_ = instance.Close()
		return fmt.Errorf("запуск sing-box: %w", err)
	}
	t.instance = instance
	return nil
}

func waitInterfaceGone(name string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat("/sys/class/net/" + name); os.IsNotExist(err) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (t *SingTunnel) Stop() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.instance == nil {
		return nil
	}
	err := t.instance.Close()
	t.instance = nil
	return err
}

func (t *SingTunnel) Running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.instance != nil
}

func vlessOutbound(p *config.Profile) map[string]any {
	proxy := map[string]any{
		"type":            "vless",
		"tag":             "proxy",
		"server":          p.Server,
		"server_port":     int(p.Port),
		"uuid":            p.UUID,
		"packet_encoding": "xudp",
	}
	if p.Flow != "" {
		proxy["flow"] = p.Flow
	}
	if p.Security == "tls" || p.Security == "reality" {
		fp := p.Fingerprint
		if fp == "" {
			fp = "chrome"
		}
		tls := map[string]any{
			"enabled": true,
			"utls":    map[string]any{"enabled": true, "fingerprint": fp},
		}
		if p.SNI != "" {
			tls["server_name"] = p.SNI
		}
		if len(p.ALPN) > 0 {
			tls["alpn"] = p.ALPN
		}
		if p.Security == "reality" {
			tls["reality"] = map[string]any{
				"enabled":    true,
				"public_key": p.PublicKey,
				"short_id":   p.ShortID,
			}
		}
		proxy["tls"] = tls
	}
	if p.Transport == "ws" {
		ws := map[string]any{"type": "ws"}
		if p.WSPath != "" {
			ws["path"] = p.WSPath
		}
		if p.WSHost != "" {
			ws["headers"] = map[string]any{"Host": p.WSHost}
		}
		proxy["transport"] = ws
	}
	return proxy
}

const (
	geoipRURuleSet   = "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-ru.srs"
	geositeRURuleSet = "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-category-ru.srs"
)

func firstHost(s string) string {
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if f != "" {
			return f
		}
	}
	return "1.1.1.1"
}

func buildConfig(p *config.Profile, mode string, socksPort int, s store.Settings, dir string) ([]byte, error) {
	if p.Transport != "" && p.Transport != "tcp" && p.Transport != "ws" {
		return nil, fmt.Errorf("транспорт %q пока не поддержан (только tcp/ws)", p.Transport)
	}

	var inbound map[string]any
	if mode == "proxy" {
		inbound = map[string]any{
			"type":        "mixed",
			"tag":         "in",
			"listen":      "127.0.0.1",
			"listen_port": socksPort,
		}
	} else {
		stack := s.TunStack
		if stack == "" {
			stack = "gvisor"
		}
		inbound = map[string]any{
			"type":           "tun",
			"tag":            "in",
			"interface_name": TunInterfaceName,
			"address":        []string{"10.198.0.1/30"},
			"auto_route":     true,
			"strict_route":   false,
			"stack":          stack,
		}
	}

	useFakeIP := s.FakeIP && mode != "proxy"
	needCache := useFakeIP || (s.SplitRU)

	dnsServers := []any{
		map[string]any{"tag": "remote", "type": "https", "server": firstHost(s.DNSRemote), "detour": "proxy",
			"domain_resolver": map[string]any{"server": "direct", "strategy": "ipv4_only"}},
		map[string]any{"tag": "direct", "type": "udp", "server": firstHost(s.DNSDirect)},
	}
	dnsRules := []any{}
	if s.SplitRU {
		dnsRules = append(dnsRules, map[string]any{"rule_set": "geosite-ru", "server": "direct"})
	}
	if useFakeIP {
		dnsServers = append(dnsServers, map[string]any{"tag": "fakeip", "type": "fakeip", "inet4_range": "198.18.0.0/15"})
		dnsRules = append(dnsRules, map[string]any{"query_type": []string{"A", "AAAA"}, "server": "fakeip"})
	}
	dns := map[string]any{
		"servers":           dnsServers,
		"rules":             dnsRules,
		"final":             "remote",
		"strategy":          "ipv4_only",
		"independent_cache": true,
	}

	routeRules := []any{
		map[string]any{"action": "sniff"},
		map[string]any{"protocol": "dns", "action": "hijack-dns"},
		map[string]any{"ip_is_private": true, "outbound": "direct"},
	}
	route := map[string]any{
		"final":                   "proxy",
		"auto_detect_interface":   true,
		"default_domain_resolver": map[string]any{"server": "direct", "strategy": "ipv4_only"},
	}
	if s.SplitRU {
		routeRules = append(routeRules, map[string]any{"rule_set": []string{"geoip-ru", "geosite-ru"}, "outbound": "direct"})
		// Качаем через прокси: без кэша sing-box тянет rule-set синхронно при
		// старте без таймаута, а raw.githubusercontent.com напрямую из РФ
		// блокируется — старт зависает и статус навсегда остаётся CONNECTING.
		route["rule_set"] = []any{
			map[string]any{"tag": "geoip-ru", "type": "remote", "format": "binary", "url": geoipRURuleSet, "download_detour": "proxy"},
			map[string]any{"tag": "geosite-ru", "type": "remote", "format": "binary", "url": geositeRURuleSet, "download_detour": "proxy"},
		}
	}
	route["rules"] = routeRules

	cfg := map[string]any{
		"log": map[string]any{
			"level":     "warn",
			"timestamp": true,
			"output":    filepath.Join(dir, "core-"+mode+".log"),
		},
		"dns":      dns,
		"inbounds": []any{inbound},
		"outbounds": []any{
			vlessOutbound(p),
			map[string]any{"type": "direct", "tag": "direct"},
		},
		"route": route,
	}
	experimental := map[string]any{
		"clash_api": map[string]any{
			"external_controller": ClashController,
			"secret":              ClashSecret,
		},
	}
	if needCache {
		experimental["cache_file"] = map[string]any{
			"enabled":      true,
			"path":         filepath.Join(dir, "cache-"+mode+".db"),
			"store_fakeip": useFakeIP,
		}
	}
	cfg["experimental"] = experimental
	return stdjson.Marshal(cfg)
}
