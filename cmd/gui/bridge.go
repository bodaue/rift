package main

import (
	"context"
	"net"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/wailsapp/wails/v3/pkg/application"

	riftv1 "github.com/bodaue/rift/internal/ipc/rift/v1"
	"github.com/bodaue/rift/internal/ipc/rift/v1/riftv1connect"
)

type ProfileDTO struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Server   string `json:"server"`
	Port     uint32 `json:"port"`
}

type StatusDTO struct {
	State           string `json:"state"`
	ActiveProfileID string `json:"activeProfileId"`
	Message         string `json:"message"`
	ExitIP          string `json:"exitIp"`
}

type StatsDTO struct {
	UplinkTotal   uint64 `json:"uplinkTotal"`
	DownlinkTotal uint64 `json:"downlinkTotal"`
	UplinkSpeed   uint64 `json:"uplinkSpeed"`
	DownlinkSpeed uint64 `json:"downlinkSpeed"`
}

type LogDTO struct {
	TS    string `json:"ts"`
	Level string `json:"level"`
	Msg   string `json:"msg"`
}

type SettingsDTO struct {
	DNSRemote  string `json:"dnsRemote"`
	DNSDirect  string `json:"dnsDirect"`
	FakeIP     bool   `json:"fakeip"`
	SplitRU    bool   `json:"splitRu"`
	TunStack   string `json:"tunStack"`
	TunEnabled bool   `json:"tunEnabled"`
	Autostart  bool   `json:"autostart"`
}

type ConnectionDTO struct {
	Host      string `json:"host"`
	Dest      string `json:"dest"`
	Network   string `json:"network"`
	Outbound  string `json:"outbound"`
	Upload    uint64 `json:"upload"`
	Download  uint64 `json:"download"`
	UpSpeed   uint64 `json:"upSpeed"`
	DownSpeed uint64 `json:"downSpeed"`
	Rule      string `json:"rule"`
}

type ConnectionsDTO struct {
	Connections []ConnectionDTO `json:"connections"`
	TotalUp     uint64          `json:"totalUp"`
	TotalDown   uint64          `json:"totalDown"`
}

type Bridge struct {
	client riftv1connect.RiftServiceClient
	daemon *daemonManager
	app    *application.App
}

func newDaemonClient(socket string) riftv1connect.RiftServiceClient {
	httpClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socket)
			},
		},
	}
	return riftv1connect.NewRiftServiceClient(httpClient, "http://unix")
}

const (
	rpcTimeout     = 15 * time.Second
	connectTimeout = 45 * time.Second
)

func callCtx(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

func (b *Bridge) ListProfiles() ([]ProfileDTO, error) {
	ctx, cancel := callCtx(rpcTimeout)
	defer cancel()
	resp, err := b.client.ListProfiles(ctx, connect.NewRequest(&riftv1.ListProfilesRequest{}))
	if err != nil {
		return nil, err
	}
	out := make([]ProfileDTO, 0, len(resp.Msg.GetProfiles()))
	for _, p := range resp.Msg.GetProfiles() {
		out = append(out, toProfileDTO(p))
	}
	return out, nil
}

func (b *Bridge) AddProfile(uri string) (ProfileDTO, error) {
	ctx, cancel := callCtx(rpcTimeout)
	defer cancel()
	resp, err := b.client.AddProfileFromURI(ctx, connect.NewRequest(&riftv1.AddProfileFromURIRequest{Uri: uri}))
	if err != nil {
		return ProfileDTO{}, err
	}
	return toProfileDTO(resp.Msg), nil
}

func (b *Bridge) RemoveProfile(id string) error {
	ctx, cancel := callCtx(rpcTimeout)
	defer cancel()
	_, err := b.client.RemoveProfile(ctx, connect.NewRequest(&riftv1.RemoveProfileRequest{Id: id}))
	return err
}

func (b *Bridge) Connect(profileID string) (StatusDTO, error) {
	if err := b.daemon.ensure(); err != nil {
		return StatusDTO{}, err
	}
	ctx, cancel := callCtx(connectTimeout)
	defer cancel()
	resp, err := b.client.Connect(ctx, connect.NewRequest(&riftv1.ConnectRequest{ProfileId: profileID}))
	if err != nil {
		return StatusDTO{}, err
	}
	return toStatusDTO(resp.Msg), nil
}

func (b *Bridge) Disconnect() (StatusDTO, error) {
	ctx, cancel := callCtx(rpcTimeout)
	defer cancel()
	resp, err := b.client.Disconnect(ctx, connect.NewRequest(&riftv1.DisconnectRequest{}))
	if err != nil {
		return StatusDTO{}, err
	}
	return toStatusDTO(resp.Msg), nil
}

func (b *Bridge) GetStatus() (StatusDTO, error) {
	ctx, cancel := callCtx(rpcTimeout)
	defer cancel()
	resp, err := b.client.GetStatus(ctx, connect.NewRequest(&riftv1.GetStatusRequest{}))
	if err != nil {
		return StatusDTO{}, err
	}
	return toStatusDTO(resp.Msg), nil
}

func (b *Bridge) GetSettings() (SettingsDTO, error) {
	ctx, cancel := callCtx(rpcTimeout)
	defer cancel()
	resp, err := b.client.GetSettings(ctx, connect.NewRequest(&riftv1.GetSettingsRequest{}))
	if err != nil {
		return SettingsDTO{}, err
	}
	return settingsDTO(resp.Msg), nil
}

func (b *Bridge) UpdateSettings(s SettingsDTO) (SettingsDTO, error) {
	ctx, cancel := callCtx(rpcTimeout)
	defer cancel()
	resp, err := b.client.UpdateSettings(ctx, connect.NewRequest(&riftv1.UpdateSettingsRequest{
		Settings: &riftv1.Settings{
			DnsRemote:  s.DNSRemote,
			DnsDirect:  s.DNSDirect,
			Fakeip:     s.FakeIP,
			SplitRu:    s.SplitRU,
			TunStack:   s.TunStack,
			TunEnabled: s.TunEnabled,
			Autostart:  s.Autostart,
		},
	}))
	if err != nil {
		return SettingsDTO{}, err
	}
	out := settingsDTO(resp.Msg)
	syncAutostart(out.Autostart)
	return out, nil
}

// shutdownDaemon гасит туннель и демон через RPC — в отличие от daemon.stop(),
// достаёт и «усыновлённый» демон, которого запустил не этот процесс.
func (b *Bridge) shutdownDaemon() {
	ctx, cancel := callCtx(3 * time.Second)
	defer cancel()
	_, _ = b.client.Shutdown(ctx, connect.NewRequest(&riftv1.ShutdownRequest{}))
}

func (b *Bridge) watch(ctx context.Context) {
	go b.watchStatus(ctx)
	go b.watchStats(ctx)
	go b.watchLogs(ctx)
	go b.watchConnections(ctx)
}

func (b *Bridge) watchStatus(ctx context.Context) {
	lost := true // до первого стрима UI и так показывает "disconnected"
	for {
		if stream, err := b.client.WatchStatus(ctx, connect.NewRequest(&riftv1.WatchStatusRequest{})); err == nil {
			for stream.Receive() {
				lost = false
				b.app.Event.Emit("status", toStatusDTO(stream.Msg()))
			}
			_ = stream.Close()
		}
		// Демон умер: без этого UI навсегда застревает в последнем статусе.
		if !lost && !b.daemon.dialable() {
			lost = true
			b.app.Event.Emit("status", StatusDTO{State: "disconnected", Message: "Демон riftd недоступен"})
		}
		if !sleep(ctx, time.Second) {
			return
		}
	}
}

func (b *Bridge) watchStats(ctx context.Context) {
	for {
		if stream, err := b.client.WatchStats(ctx, connect.NewRequest(&riftv1.WatchStatsRequest{})); err == nil {
			for stream.Receive() {
				m := stream.Msg()
				b.app.Event.Emit("stats", StatsDTO{
					UplinkTotal:   m.GetUplinkTotal(),
					DownlinkTotal: m.GetDownlinkTotal(),
					UplinkSpeed:   m.GetUplinkSpeed(),
					DownlinkSpeed: m.GetDownlinkSpeed(),
				})
			}
			_ = stream.Close()
		}
		if !sleep(ctx, time.Second) {
			return
		}
	}
}

func (b *Bridge) watchLogs(ctx context.Context) {
	for {
		if stream, err := b.client.WatchLogs(ctx, connect.NewRequest(&riftv1.WatchLogsRequest{})); err == nil {
			for stream.Receive() {
				m := stream.Msg()
				b.app.Event.Emit("log", LogDTO{TS: m.GetTs(), Level: m.GetLevel(), Msg: m.GetMsg()})
			}
			_ = stream.Close()
		}
		if !sleep(ctx, time.Second) {
			return
		}
	}
}

func (b *Bridge) watchConnections(ctx context.Context) {
	for {
		if stream, err := b.client.WatchConnections(ctx, connect.NewRequest(&riftv1.WatchConnectionsRequest{})); err == nil {
			for stream.Receive() {
				m := stream.Msg()
				dto := ConnectionsDTO{TotalUp: m.GetTotalUp(), TotalDown: m.GetTotalDown()}
				for _, c := range m.GetConnections() {
					dto.Connections = append(dto.Connections, ConnectionDTO{
						Host:      c.GetHost(),
						Dest:      c.GetDest(),
						Network:   c.GetNetwork(),
						Outbound:  c.GetOutbound(),
						Upload:    c.GetUpload(),
						Download:  c.GetDownload(),
						UpSpeed:   c.GetUpSpeed(),
						DownSpeed: c.GetDownSpeed(),
						Rule:      c.GetRule(),
					})
				}
				b.app.Event.Emit("connections", dto)
			}
			_ = stream.Close()
		}
		if !sleep(ctx, time.Second) {
			return
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func toProfileDTO(p *riftv1.Profile) ProfileDTO {
	return ProfileDTO{
		ID:       p.GetId(),
		Name:     p.GetName(),
		Protocol: p.GetProtocol(),
		Server:   p.GetServer(),
		Port:     p.GetPort(),
	}
}

func toStatusDTO(s *riftv1.Status) StatusDTO {
	return StatusDTO{
		State:           stateString(s.GetState()),
		ActiveProfileID: s.GetActiveProfileId(),
		Message:         s.GetMessage(),
		ExitIP:          s.GetExitIp(),
	}
}

func settingsDTO(m *riftv1.Settings) SettingsDTO {
	return SettingsDTO{
		DNSRemote:  m.GetDnsRemote(),
		DNSDirect:  m.GetDnsDirect(),
		FakeIP:     m.GetFakeip(),
		SplitRU:    m.GetSplitRu(),
		TunStack:   m.GetTunStack(),
		TunEnabled: m.GetTunEnabled(),
		Autostart:  m.GetAutostart(),
	}
}

func stateString(s riftv1.ConnState) string {
	switch s {
	case riftv1.ConnState_CONN_STATE_CONNECTING:
		return "connecting"
	case riftv1.ConnState_CONN_STATE_CONNECTED:
		return "connected"
	case riftv1.ConnState_CONN_STATE_ERROR:
		return "error"
	default:
		return "disconnected"
	}
}
