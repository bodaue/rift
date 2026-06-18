package core

import (
	"context"
	stdjson "encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	singjson "github.com/sagernet/sing/common/json"

	"github.com/bodaue/rift/internal/config"
	"github.com/bodaue/rift/internal/store"
)

const (
	// TunInterfaceName — фикс. имя TUN-устройства (для чтения счётчиков трафика).
	TunInterfaceName = "rift0"
	// ClashController/ClashSecret — локальный clash-API sing-box (список соединений).
	ClashController = "127.0.0.1:9595"
	ClashSecret     = "rift-local-9f3a2b"
)

// SingTunnel — настоящее ядро на встроенном sing-box.
// mode: "tun" (системный туннель, нужен root) или "mixed" (локальный SOCKS, без root).
type SingTunnel struct {
	socksPort int
	dir       string // куда писать кэш fakeip и лог ядра

	mu       sync.Mutex
	instance *box.Box
}

// NewSing создаёт ядро sing-box. Режим (системный TUN или локальный SOCKS)
// выбирается при каждом Start по настройке settings.TunEnabled.
func NewSing(socksPort int, dir string) *SingTunnel {
	if socksPort == 0 {
		socksPort = 1080
	}
	return &SingTunnel{socksPort: socksPort, dir: dir}
}

// Start собирает конфиг из профиля и настроек и поднимает sing-box.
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
	cfg, err := buildConfig(p, mode, t.socksPort, s, t.dir)
	if err != nil {
		return fmt.Errorf("сборка конфига: %w", err)
	}

	ctx := include.Context(context.Background())
	opts, err := singjson.UnmarshalExtendedContext[option.Options](ctx, cfg)
	if err != nil {
		return fmt.Errorf("разбор конфига sing-box: %w", err)
	}

	// Создаём (но НЕ стартуем) новый box до закрытия старого: парсинг/валидация
	// конфига — самые частые ошибки при смене настроек «на лету», ловим их, пока
	// старое соединение ещё живо. TUN/clash-порт занимает только Start(), поэтому
	// конфликта двух box на этом этапе нет.
	instance, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		return fmt.Errorf("создание sing-box: %w", err)
	}

	if t.instance != nil {
		_ = t.instance.Close()
		t.instance = nil
	}
	if err := instance.Start(); err != nil {
		_ = instance.Close()
		return fmt.Errorf("запуск sing-box: %w", err)
	}
	t.instance = instance
	return nil
}

// Stop останавливает туннель.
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

// Running сообщает, поднят ли туннель.
func (t *SingTunnel) Running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.instance != nil
}

// vlessOutbound собирает VLESS-аутбаунд из профиля.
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

// firstHost берёт первый сервер из строки (через запятую/пробел). Стоковый sing-box
// использует один DNS на путь, поэтому список не «гоняется» — берём первый.
func firstHost(s string) string {
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if f != "" {
			return f
		}
	}
	return "1.1.1.1" // пусто/одни разделители — безопасный дефолт, иначе ядро не стартует
}

// buildConfig собирает JSON-конфиг sing-box из профиля и настроек.
func buildConfig(p *config.Profile, mode string, socksPort int, s store.Settings, dir string) ([]byte, error) {
	// Поддерживаем только tcp/ws — для grpc/h2/quic vlessOutbound молча соберёт
	// конфиг без транспорта, и узел не подключится. Лучше явная ошибка.
	if p.Transport != "" && p.Transport != "tcp" && p.Transport != "ws" {
		return nil, fmt.Errorf("транспорт %q пока не поддержан (только tcp/ws)", p.Transport)
	}

	// --- inbound ---
	// mode "proxy" → локальный SOCKS/HTTP (без root); иначе системный TUN.
	// NB: "mixed" здесь — тип inbound'а sing-box (SOCKS+HTTP на одном порту),
	// это НЕ то же самое, что TUN-стек "mixed" (см. settings.TunStack).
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
			// 10.198.0.1/30 — вне LAN (192.168.x), docker (172.17–172.23) и Karing (10.20.x)
			"address":      []string{"10.198.0.1/30"},
			"auto_route":   true,
			"strict_route": false,
			"stack":        stack,
		}
	}

	useFakeIP := s.FakeIP && mode != "proxy" // fakeip требует cache_file → только в TUN (под root)
	needCache := useFakeIP || (s.SplitRU)    // cache_file нужен для fakeip и для кэша rule-set

	// --- DNS ---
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

	// --- route ---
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
		route["rule_set"] = []any{
			map[string]any{"tag": "geoip-ru", "type": "remote", "format": "binary", "url": geoipRURuleSet, "download_detour": "direct"},
			map[string]any{"tag": "geosite-ru", "type": "remote", "format": "binary", "url": geositeRURuleSet, "download_detour": "direct"},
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
		// clash-API для списка активных соединений (читает riftd на localhost).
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
