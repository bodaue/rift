// Package store — персистентное хранилище профилей и настроек Rift (JSON-файл).
package store

import (
	stdjson "encoding/json"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/bodaue/rift/internal/config"
)

// Settings — пользовательские настройки.
type Settings struct {
	DNSRemote  string `json:"dnsRemote"`  // DNS для проксируемых запросов (DoH)
	DNSDirect  string `json:"dnsDirect"`  // прямой DNS (РФ/bootstrap)
	FakeIP     bool   `json:"fakeip"`     // включить FakeIP (как в Karing)
	SplitRU    bool   `json:"splitRu"`    // РФ напрямую (geosite/geoip ru → direct)
	TunStack   string `json:"tunStack"`   // gvisor | system | mixed
	TunEnabled bool   `json:"tunEnabled"` // системный TUN (иначе локальный SOCKS)
	Autostart  bool   `json:"autostart"`  // запуск при входе в систему + авто-подключение
}

// DefaultSettings — разумные дефолты (близко к Karing).
func DefaultSettings() Settings {
	return Settings{
		DNSRemote:  "1.1.1.1",
		DNSDirect:  "1.1.1.1",
		FakeIP:     true,
		SplitRU:    false,
		TunStack:   "gvisor",
		TunEnabled: false,
	}
}

func (s Settings) withDefaults() Settings {
	d := DefaultSettings()
	if s.DNSRemote == "" {
		s.DNSRemote = d.DNSRemote
	}
	if s.DNSDirect == "" {
		s.DNSDirect = d.DNSDirect
	}
	if s.TunStack == "" {
		s.TunStack = d.TunStack
	}
	return s
}

type state struct {
	Profiles []*config.Profile `json:"profiles"`
	Settings Settings          `json:"settings"`
}

// Store — потокобезопасное хранилище, сохраняющееся в JSON-файл.
type Store struct {
	mu    sync.Mutex
	path  string
	uid   int // владелец файлов (реальный юзер при запуске под root); -1 = не менять
	gid   int
	state state
}

// Open загружает хранилище из стандартного пути (или создаёт с дефолтами).
func Open() (*Store, error) {
	dir, uid, gid := configDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if uid >= 0 {
		// Под pkexec/setuid каталоги мог создать root — возвращаем владельца юзеру,
		// включая родительский ~/.config (иначе обычные приложения не смогут в него писать).
		_ = os.Chown(dir, uid, gid)
		_ = os.Chown(filepath.Dir(dir), uid, gid)
	}
	st := &Store{
		path:  filepath.Join(dir, "state.json"),
		uid:   uid,
		gid:   gid,
		state: state{Settings: DefaultSettings()},
	}
	switch data, err := os.ReadFile(st.path); {
	case err == nil:
		var loaded state
		if err := stdjson.Unmarshal(data, &loaded); err != nil {
			// Битый state.json НЕ перезаписываем вслепую (иначе потеряем профили):
			// отодвигаем в .bak и стартуем с дефолтами.
			_ = os.Rename(st.path, st.path+".bak")
		} else {
			st.state = loaded
			st.state.Settings = loaded.Settings.withDefaults()
		}
	case !os.IsNotExist(err):
		return nil, err // например, нет прав — лучше упасть явно, чем затереть данные
	}
	return st, nil
}

// Dir возвращает каталог хранилища (туда же кладём кэш fakeip и лог ядра).
func (s *Store) Dir() string { return filepath.Dir(s.path) }

// Profiles возвращает копию списка профилей.
func (s *Store) Profiles() []*config.Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*config.Profile, len(s.state.Profiles))
	copy(out, s.state.Profiles)
	return out
}

// Profile ищет профиль по id.
func (s *Store) Profile(id string) *config.Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.state.Profiles {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// AddProfile добавляет (или обновляет) профиль и сохраняет.
func (s *Store) AddProfile(p *config.Profile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	updated := false
	for i, x := range s.state.Profiles {
		if x.ID == p.ID {
			s.state.Profiles[i] = p
			updated = true
			break
		}
	}
	if !updated {
		s.state.Profiles = append(s.state.Profiles, p)
	}
	return s.persistLocked()
}

// RemoveProfile удаляет профиль и сохраняет.
func (s *Store) RemoveProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, x := range s.state.Profiles {
		if x.ID == id {
			s.state.Profiles = append(s.state.Profiles[:i], s.state.Profiles[i+1:]...)
			break
		}
	}
	return s.persistLocked()
}

// Settings возвращает текущие настройки.
func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Settings
}

// SetSettings сохраняет настройки.
func (s *Store) SetSettings(v Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Settings = v.withDefaults()
	return s.persistLocked()
}

// persistLocked сериализует и атомарно пишет состояние. Вызывается ТОЛЬКО под
// взятым s.mu — снапшот на диск согласован с конкурентными мутациями, и нет риска
// рекурсивно взять нереентрантный мьютекс.
func (s *Store) persistLocked() error {
	data, err := stdjson.MarshalIndent(&s.state, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.path, data, s.uid, s.gid)
}

// writeFileAtomic пишет в уникальный temp с fsync и атомарно переименовывает поверх
// цели. Уникальное имя — чтобы конкурентные записи не затирали один и тот же .tmp;
// fsync — чтобы при сбое питания не получить переименованный, но пустой файл.
func writeFileAtomic(path string, data []byte, uid, gid int) error {
	f, err := os.CreateTemp(filepath.Dir(path), "state-*.json.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op после успешного Rename
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o644)
	if uid >= 0 {
		_ = os.Chown(tmp, uid, gid) // файл остаётся юзерским даже когда демон под root (pkexec)
	}
	return os.Rename(tmp, path)
}

// configDir — каталог настроек + uid/gid реального пользователя. Под pkexec/sudo
// (демон работает как root) берём домашку вызвавшего юзера, чтобы путь и владелец
// файлов совпадали в обоих режимах.
func configDir() (dir string, uid, gid int) {
	uid, gid = -1, -1
	var home string
	// setuid root: euid=0, но реальный uid — пользователь. Берём его домашку и
	// оставляем файлы за ним (чтобы state.json не стал root-owned).
	if os.Geteuid() == 0 && os.Getuid() != 0 {
		if usr, err := user.LookupId(strconv.Itoa(os.Getuid())); err == nil && usr.HomeDir != "" {
			return filepath.Join(usr.HomeDir, ".config", "rift"), os.Getuid(), atoi(usr.Gid)
		}
	}
	if u := os.Getenv("PKEXEC_UID"); u != "" {
		if usr, err := user.LookupId(u); err == nil {
			home, uid, gid = usr.HomeDir, atoi(usr.Uid), atoi(usr.Gid)
		}
	}
	if home == "" {
		if u := os.Getenv("SUDO_USER"); u != "" {
			if usr, err := user.Lookup(u); err == nil {
				home, uid, gid = usr.HomeDir, atoi(usr.Uid), atoi(usr.Gid)
			}
		}
	}
	if home != "" {
		return filepath.Join(home, ".config", "rift"), uid, gid
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "rift"), -1, -1
	}
	return filepath.Join(os.TempDir(), "rift"), -1, -1
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }
