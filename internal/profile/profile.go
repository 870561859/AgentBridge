// Package profile stores public settings separately from a user-protected identity.
package profile

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"
)

type Folder struct {
	ID       string
	Path     string
	Enabled  bool
	Writable bool
}

type ServiceHotkeys struct {
	Start  string
	Stop   string
	Toggle string
}

type Settings struct {
	FullControl       bool // Manual preference only. Login startup is always workspace mode.
	Address           string
	Port              int
	Fixed             bool
	Folders           []Folder
	TrayNotifications bool
	SFTP              bool
	SkippedUpdate     string `json:",omitempty"`
	ServiceHotkeys    ServiceHotkeys
}

type vault struct {
	Seed     []byte
	Password string
}
type Protector interface {
	Seal([]byte) ([]byte, error)
	Open([]byte) ([]byte, error)
}

type Profile struct {
	Settings
	Signer    ssh.Signer
	home      string
	protector Protector
	vault     vault
	temporary string
}

func password() string {
	b := make([]byte, 18)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func Load(home string, p Protector) (*Profile, error) {
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}
	// Unmarshal into defaults so new preferences also work when upgrading.
	defaults := Settings{Port: 2222, TrayNotifications: true, SFTP: true}
	v := &Profile{home: home, protector: p, temporary: password(), Settings: defaults}
	data, err := os.ReadFile(filepath.Join(home, "settings.json"))
	fresh := errors.Is(err, os.ErrNotExist)
	if !fresh {
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &v.Settings); err != nil {
			return nil, err
		}
		if err = validate(v.Settings); err != nil {
			return nil, err
		}
	}
	data, err = os.ReadFile(filepath.Join(home, "identity.bin"))
	if errors.Is(err, os.ErrNotExist) && fresh {
		seed := make([]byte, ed25519.SeedSize)
		rand.Read(seed)
		if err = v.saveVault(vault{seed, password()}); err != nil {
			return nil, err
		}
	} else {
		if err != nil {
			return nil, fmt.Errorf("读取设备身份失败，未自动替换凭据 %w", err)
		}
		plain, err := p.Open(data)
		if err != nil {
			return nil, fmt.Errorf("无法用当前 Windows 帐户解密设备身份 %w", err)
		}
		defer clear(plain)
		if json.Unmarshal(plain, &v.vault) != nil || len(v.vault.Seed) != ed25519.SeedSize || !ValidPassword(v.vault.Password) {
			return nil, errors.New("设备凭据损坏")
		}
	}
	v.Signer, err = ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(v.vault.Seed))
	if err != nil {
		return nil, err
	}
	if fresh {
		err = v.Save(v.Settings)
	}
	return v, err
}

func validate(s Settings) error {
	if s.Port < 1024 || s.Port > 65535 || len(s.Folders) > 128 {
		return errors.New("端口或目录数量超出范围")
	}
	ids := map[string]bool{}
	for _, f := range s.Folders {
		if len(f.ID) != 8 || ids[f.ID] || strings.ContainsAny(f.ID, "/\\: ") || !filepath.IsAbs(f.Path) {
			return errors.New("无效目录配置")
		}
		ids[f.ID] = true
	}
	return nil
}

func (v *Profile) Copy() Settings {
	s := v.Settings
	s.Folders = slices.Clone(s.Folders)
	return s
}

func (v *Profile) Password() string {
	if v.Fixed {
		return v.vault.Password
	}
	return v.temporary
}

func (v *Profile) Reset() error {
	if v.Fixed {
		return v.saveVault(vault{v.vault.Seed, password()})
	}
	v.temporary = password()
	return nil
}

func (v *Profile) saveVault(secret vault) error {
	plain, err := json.Marshal(secret)
	if err != nil {
		return err
	}
	defer clear(plain)
	sealed, err := v.protector.Seal(plain)
	if err != nil {
		return err
	}
	if err = replace(v.home, "identity.bin", sealed); err != nil {
		return err
	}
	v.vault = secret
	return nil
}

func (v *Profile) Save(s Settings) error {
	if err := validate(s); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err = replace(v.home, "settings.json", data); err != nil {
		return err
	}
	if v.Fixed && !s.Fixed {
		v.temporary = password()
	}
	v.Settings = s
	return nil
}

func replace(home, name string, data []byte) error {
	f, err := os.CreateTemp(home, ".save-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(home, name))
}

func ValidPassword(s string) bool {
	if len(s) < 20 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if r < 33 || r > 126 {
			return false
		}
	}
	return true
}

func (v *Profile) SetFixed(value string) error {
	if !v.Fixed || !ValidPassword(value) {
		return errors.New("需要有效的固定密码")
	}
	return v.saveVault(vault{v.vault.Seed, value})
}
