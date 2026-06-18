// Package config парсит share-ссылки и подписки в профили прокси-узлов.
package config

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Profile — распарсенный прокси-узел. Поля сверх базовых нужны,
// чтобы из профиля собрать sing-box outbound.
type Profile struct {
	ID       string
	Name     string
	Protocol string // vless, vmess, trojan, ...
	Server   string
	Port     uint16
	RawURI   string

	UUID        string
	Flow        string
	Security    string // tls, reality, none
	SNI         string
	Fingerprint string
	PublicKey   string // reality pbk
	ShortID     string // reality sid
	ALPN        []string
	Transport   string // "", ws, grpc
	WSPath      string
	WSHost      string
}

// ParseURI определяет схему ссылки и парсит её в Profile.
func ParseURI(raw string) (*Profile, error) {
	raw = strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(raw, "vless://"):
		return parseVLESS(raw)
	default:
		scheme := raw
		if i := strings.Index(raw, "://"); i > 0 {
			scheme = raw[:i]
		}
		return nil, fmt.Errorf("протокол %q пока не поддержан", scheme)
	}
}

// parseVLESS разбирает vless://<uuid>@<host>:<port>?<params>#<name>.
func parseVLESS(raw string) (*Profile, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("vless: невалидный URL: %w", err)
	}
	if u.User == nil || u.User.Username() == "" {
		return nil, fmt.Errorf("vless: отсутствует uuid")
	}
	if u.Port() == "" {
		return nil, fmt.Errorf("vless: в ссылке не указан порт")
	}
	portNum, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil {
		return nil, fmt.Errorf("vless: невалидный порт %q: %w", u.Port(), err)
	}
	q := u.Query()

	p := &Profile{
		Protocol:    "vless",
		Server:      u.Hostname(),
		Port:        uint16(portNum),
		RawURI:      raw,
		UUID:        u.User.Username(),
		Flow:        q.Get("flow"),
		Security:    q.Get("security"),
		SNI:         q.Get("sni"),
		Fingerprint: q.Get("fp"),
		PublicKey:   q.Get("pbk"),
		ShortID:     q.Get("sid"),
		Transport:   q.Get("type"),
		WSPath:      q.Get("path"),
		WSHost:      q.Get("host"),
	}
	if alpn := q.Get("alpn"); alpn != "" {
		for _, a := range strings.Split(alpn, ",") {
			if a = strings.TrimSpace(a); a != "" {
				p.ALPN = append(p.ALPN, a)
			}
		}
	}
	if p.Security == "" {
		p.Security = "none"
	}
	// type=tcp означает отсутствие отдельного транспорта
	if p.Transport == "tcp" {
		p.Transport = ""
	}
	if name := u.Fragment; name != "" {
		p.Name = name
	} else {
		p.Name = fmt.Sprintf("%s:%d", p.Server, p.Port)
	}
	p.ID = idFor(raw)
	return p, nil
}

// idFor даёт стабильный короткий id по содержимому ссылки.
func idFor(raw string) string {
	sum := sha1.Sum([]byte(raw))
	return hex.EncodeToString(sum[:8])
}
