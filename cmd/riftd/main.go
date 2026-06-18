// Command riftd — привилегированный демон Rift: поднимает прокси-ядро (sing-box) и
// TUN, отдаёт управление по ConnectRPC через unix-сокет. Профили и настройки
// хранятся на диске (internal/store).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/bodaue/rift/internal/config"
	"github.com/bodaue/rift/internal/core"
	riftv1 "github.com/bodaue/rift/internal/ipc/rift/v1"
	"github.com/bodaue/rift/internal/ipc/rift/v1/riftv1connect"
	"github.com/bodaue/rift/internal/store"
)

const defaultSocket = "/tmp/rift.sock"

// service реализует riftv1connect.RiftServiceHandler.
type service struct {
	store  *store.Store
	tunnel core.Tunnel

	mu     sync.Mutex
	status *riftv1.Status

	subsMu sync.Mutex
	subs   map[chan *riftv1.Status]struct{}

	quit     chan struct{}
	quitOnce sync.Once

	log *slog.Logger
}

var _ riftv1connect.RiftServiceHandler = (*service)(nil)

func newService(log *slog.Logger, st *store.Store, tunnel core.Tunnel) *service {
	return &service{
		store:  st,
		tunnel: tunnel,
		status: &riftv1.Status{State: riftv1.ConnState_CONN_STATE_DISCONNECTED},
		subs:   map[chan *riftv1.Status]struct{}{},
		quit:   make(chan struct{}),
		log:    log,
	}
}

// setStatus сохраняет статус и рассылает подписчикам. proto-сообщения НЕ
// потокобезопасны (общий sizeCache при маршалинге), поэтому и в хранилище, и
// каждому подписчику кладём отдельную копию — чтобы исходный объект (его маршалит
// горутина RPC-ответа) и читатели не трогали один и тот же объект параллельно.
func (s *service) setStatus(st *riftv1.Status) {
	s.mu.Lock()
	s.status = proto.Clone(st).(*riftv1.Status)
	s.mu.Unlock()

	s.subsMu.Lock()
	for ch := range s.subs {
		select {
		case ch <- proto.Clone(st).(*riftv1.Status):
		default:
		}
	}
	s.subsMu.Unlock()
}

func (s *service) snapshot() *riftv1.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return proto.Clone(s.status).(*riftv1.Status)
}

func (s *service) ListProfiles(_ context.Context, _ *connect.Request[riftv1.ListProfilesRequest]) (*connect.Response[riftv1.ListProfilesResponse], error) {
	resp := &riftv1.ListProfilesResponse{}
	for _, p := range s.store.Profiles() {
		resp.Profiles = append(resp.Profiles, toProto(p))
	}
	return connect.NewResponse(resp), nil
}

func (s *service) AddProfileFromURI(_ context.Context, req *connect.Request[riftv1.AddProfileFromURIRequest]) (*connect.Response[riftv1.Profile], error) {
	p, err := config.ParseURI(req.Msg.GetUri())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.store.AddProfile(p); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	s.log.Info("добавлен профиль", "name", p.Name, "server", p.Server)
	return connect.NewResponse(toProto(p)), nil
}

func (s *service) RemoveProfile(_ context.Context, req *connect.Request[riftv1.RemoveProfileRequest]) (*connect.Response[riftv1.RemoveProfileResponse], error) {
	if err := s.store.RemoveProfile(req.Msg.GetId()); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&riftv1.RemoveProfileResponse{}), nil
}

func (s *service) Connect(ctx context.Context, req *connect.Request[riftv1.ConnectRequest]) (*connect.Response[riftv1.Status], error) {
	p := s.store.Profile(req.Msg.GetProfileId())
	if p == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("профиль не найден"))
	}

	s.setStatus(&riftv1.Status{State: riftv1.ConnState_CONN_STATE_CONNECTING, ActiveProfileId: p.ID})
	if err := s.tunnel.Start(ctx, p, s.store.Settings()); err != nil {
		st := &riftv1.Status{State: riftv1.ConnState_CONN_STATE_ERROR, ActiveProfileId: p.ID, Message: err.Error()}
		s.setStatus(st)
		return connect.NewResponse(st), nil
	}
	st := &riftv1.Status{
		State:           riftv1.ConnState_CONN_STATE_CONNECTED,
		ActiveProfileId: p.ID,
		Message:         "Подключено · " + p.Name,
	}
	s.setStatus(st)
	return connect.NewResponse(st), nil
}

func (s *service) Disconnect(_ context.Context, _ *connect.Request[riftv1.DisconnectRequest]) (*connect.Response[riftv1.Status], error) {
	_ = s.tunnel.Stop()
	st := &riftv1.Status{State: riftv1.ConnState_CONN_STATE_DISCONNECTED}
	s.setStatus(st)
	return connect.NewResponse(st), nil
}

func (s *service) GetStatus(_ context.Context, _ *connect.Request[riftv1.GetStatusRequest]) (*connect.Response[riftv1.Status], error) {
	return connect.NewResponse(s.snapshot()), nil
}

func (s *service) GetSettings(_ context.Context, _ *connect.Request[riftv1.GetSettingsRequest]) (*connect.Response[riftv1.Settings], error) {
	return connect.NewResponse(settingsToProto(s.store.Settings())), nil
}

func (s *service) Shutdown(_ context.Context, _ *connect.Request[riftv1.ShutdownRequest]) (*connect.Response[riftv1.ShutdownResponse], error) {
	s.log.Info("получен запрос на завершение")
	_ = s.tunnel.Stop()
	s.quitOnce.Do(func() { close(s.quit) })
	return connect.NewResponse(&riftv1.ShutdownResponse{}), nil
}

func (s *service) UpdateSettings(_ context.Context, req *connect.Request[riftv1.UpdateSettingsRequest]) (*connect.Response[riftv1.Settings], error) {
	if err := s.store.SetSettings(settingsFromProto(req.Msg.GetSettings())); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(settingsToProto(s.store.Settings())), nil
}

func (s *service) WatchStatus(ctx context.Context, _ *connect.Request[riftv1.WatchStatusRequest], stream *connect.ServerStream[riftv1.Status]) error {
	ch := make(chan *riftv1.Status, 8)
	s.subsMu.Lock()
	s.subs[ch] = struct{}{}
	s.subsMu.Unlock()
	defer func() {
		s.subsMu.Lock()
		delete(s.subs, ch)
		s.subsMu.Unlock()
	}()

	if err := stream.Send(s.snapshot()); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case st := <-ch:
			if err := stream.Send(st); err != nil {
				return err
			}
		}
	}
}

func (s *service) WatchStats(ctx context.Context, _ *connect.Request[riftv1.WatchStatsRequest], stream *connect.ServerStream[riftv1.Stats]) error {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var prevRx, prevTx uint64
	var prevT time.Time
	first := true
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-t.C:
			// Считаем трафик по счётчикам TUN-устройства: tx = выгрузка, rx = загрузка.
			// Делим на фактический интервал — тикер может дрейфовать под нагрузкой.
			rx, tx := readTunStats(core.TunInterfaceName)
			var up, down uint64
			if !first {
				secs := now.Sub(prevT).Seconds()
				if secs <= 0 {
					secs = 1
				}
				if tx >= prevTx {
					up = uint64(float64(tx-prevTx) / secs)
				}
				if rx >= prevRx {
					down = uint64(float64(rx-prevRx) / secs)
				}
			}
			prevRx, prevTx, prevT, first = rx, tx, now, false
			if err := stream.Send(&riftv1.Stats{
				UplinkTotal:   tx,
				DownlinkTotal: rx,
				UplinkSpeed:   up,
				DownlinkSpeed: down,
			}); err != nil {
				return err
			}
		}
	}
}

// readTunStats читает счётчики байт TUN-устройства (0, если интерфейса нет — например, в proxy-режиме).
func readTunStats(iface string) (rx, tx uint64) {
	base := "/sys/class/net/" + iface + "/statistics/"
	return readUintFile(base + "rx_bytes"), readUintFile(base + "tx_bytes")
}

func readUintFile(path string) uint64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n
}

type clashTraffic struct{ up, down uint64 }

type clashConnResp struct {
	DownloadTotal uint64      `json:"downloadTotal"`
	UploadTotal   uint64      `json:"uploadTotal"`
	Connections   []clashConn `json:"connections"`
}

type clashConn struct {
	ID       string   `json:"id"`
	Upload   uint64   `json:"upload"`
	Download uint64   `json:"download"`
	Chains   []string `json:"chains"`
	Rule     string   `json:"rule"`
	Metadata struct {
		Network         string `json:"network"`
		Host            string `json:"host"`
		DestinationIP   string `json:"destinationIP"`
		DestinationPort string `json:"destinationPort"`
	} `json:"metadata"`
}

// fetchConnections тянет активные соединения из clash-API sing-box и считает
// скорость по каждому (дельта к прошлому снимку). Если туннель не поднят —
// clash-API недоступен и возвращается пустой список.
func fetchConnections(client *http.Client, prev map[string]clashTraffic, interval float64) *riftv1.ConnectionList {
	out := &riftv1.ConnectionList{}
	req, err := http.NewRequest(http.MethodGet, "http://"+core.ClashController+"/connections", nil)
	if err != nil {
		return out
	}
	req.Header.Set("Authorization", "Bearer "+core.ClashSecret)
	resp, err := client.Do(req)
	if err != nil {
		clear(prev)
		return out
	}
	defer resp.Body.Close()

	var data clashConnResp
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		clear(prev) // снапшот пропущен — на следующем тике считаем скорость с нуля, а не по протухшему prev
		return out
	}
	out.TotalUp = data.UploadTotal
	out.TotalDown = data.DownloadTotal

	cur := make(map[string]clashTraffic, len(data.Connections))
	for _, c := range data.Connections {
		cur[c.ID] = clashTraffic{up: c.Upload, down: c.Download}
		var upSpeed, downSpeed uint64
		if p, ok := prev[c.ID]; ok {
			if c.Upload >= p.up {
				upSpeed = uint64(float64(c.Upload-p.up) / interval)
			}
			if c.Download >= p.down {
				downSpeed = uint64(float64(c.Download-p.down) / interval)
			}
		}
		host := c.Metadata.Host
		if host == "" {
			host = c.Metadata.DestinationIP
		}
		outbound := ""
		if len(c.Chains) > 0 {
			outbound = c.Chains[0]
		}
		out.Connections = append(out.Connections, &riftv1.Connection{
			Host:      host,
			Dest:      net.JoinHostPort(c.Metadata.DestinationIP, c.Metadata.DestinationPort),
			Network:   c.Metadata.Network,
			Outbound:  outbound,
			Upload:    c.Upload,
			Download:  c.Download,
			UpSpeed:   upSpeed,
			DownSpeed: downSpeed,
			Rule:      c.Rule,
		})
	}

	clear(prev)
	for k, v := range cur {
		prev[k] = v
	}

	// самые активные — сверху, ограничиваем список
	sort.Slice(out.Connections, func(i, j int) bool {
		return out.Connections[i].Download+out.Connections[i].Upload >
			out.Connections[j].Download+out.Connections[j].Upload
	})
	if len(out.Connections) > 100 {
		out.Connections = out.Connections[:100]
	}
	return out
}

func (s *service) WatchLogs(ctx context.Context, _ *connect.Request[riftv1.WatchLogsRequest], stream *connect.ServerStream[riftv1.LogLine]) error {
	if err := stream.Send(&riftv1.LogLine{Level: "info", Msg: "riftd: поток логов подключён"}); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (s *service) WatchConnections(ctx context.Context, _ *connect.Request[riftv1.WatchConnectionsRequest], stream *connect.ServerStream[riftv1.ConnectionList]) error {
	const interval = 2.0
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	client := &http.Client{Timeout: 3 * time.Second}
	prev := map[string]clashTraffic{}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			if err := stream.Send(fetchConnections(client, prev, interval)); err != nil {
				return err
			}
		}
	}
}

func toProto(p *config.Profile) *riftv1.Profile {
	return &riftv1.Profile{
		Id:       p.ID,
		Name:     p.Name,
		Protocol: p.Protocol,
		Server:   p.Server,
		Port:     uint32(p.Port),
		RawUri:   p.RawURI,
	}
}

func settingsToProto(s store.Settings) *riftv1.Settings {
	return &riftv1.Settings{
		DnsRemote:  s.DNSRemote,
		DnsDirect:  s.DNSDirect,
		Fakeip:     s.FakeIP,
		SplitRu:    s.SplitRU,
		TunStack:   s.TunStack,
		TunEnabled: s.TunEnabled,
		Autostart:  s.Autostart,
	}
}

func settingsFromProto(m *riftv1.Settings) store.Settings {
	return store.Settings{
		DNSRemote:  m.GetDnsRemote(),
		DNSDirect:  m.GetDnsDirect(),
		FakeIP:     m.GetFakeip(),
		SplitRU:    m.GetSplitRu(),
		TunStack:   m.GetTunStack(),
		TunEnabled: m.GetTunEnabled(),
		Autostart:  m.GetAutostart(),
	}
}

func main() {
	socket := flag.String("socket", defaultSocket, "путь к unix-сокету")
	socksPort := flag.Int("socks", 1080, "порт локального SOCKS/HTTP (когда TUN выключен)")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	st, err := store.Open()
	if err != nil {
		log.Error("открыть хранилище", "err", err)
		os.Exit(1)
	}
	svc := newService(log, st, core.NewSing(*socksPort, st.Dir()))

	mux := http.NewServeMux()
	mux.Handle(riftv1connect.NewRiftServiceHandler(svc))

	_ = os.Remove(*socket)
	ln, err := net.Listen("unix", *socket)
	if err != nil {
		log.Error("не удалось открыть сокет", "err", err)
		os.Exit(1)
	}
	if err := os.Chmod(*socket, 0o666); err != nil {
		log.Warn("chmod сокета", "err", err)
	}

	srv := &http.Server{Handler: mux}
	go func() {
		log.Info("riftd слушает", "socket", *socket, "store", st.Dir())
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("serve", "err", err)
			// сервер упал — будим main, иначе демон останется «зомби» без RPC
			svc.quitOnce.Do(func() { close(svc.quit) })
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-sig:
	case <-svc.quit:
	}

	log.Info("останавливаюсь")
	_ = svc.tunnel.Stop()
	// Стримы (Watch*) завершаются только по отмене своего запроса, а Shutdown их не
	// отменяет — поэтому ждём недолго и принудительно рвём соединения через Close.
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close()
	}
	_ = ln.Close()
	_ = os.Remove(*socket)
}
