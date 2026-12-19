package main

// 账号体系：PBKDF2-HMAC-SHA256 + 每账号随机盐，落盘到 accounts.json（0600）。
// 只用标准库，保证服务端仍是单个可交叉编译的二进制、零第三方依赖。

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

const pbkdf2Iterations = 120000

var userNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]{3,32}$`)

var (
	errBadUser   = errors.New("账号需为 3-32 位字母/数字/._-")
	errBadPass   = errors.New("密码至少 6 位")
	errUserTaken = errors.New("账号已存在")
	errSignupOff = errors.New("服务端已关闭注册")
	errBadInvite = errors.New("邀请码不正确")
)

type Account struct {
	Salt    string `json:"salt"` // hex
	Hash    string `json:"hash"` // hex
	Created int64  `json:"created"`
}

type AccountStore struct {
	mu    sync.Mutex
	path  string
	Users map[string]*Account `json:"users"`
}

func openAccounts(path string) (*AccountStore, error) {
	if path == "" {
		path = "accounts.json"
	}
	s := &AccountStore{path: path, Users: map[string]*Account{}}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, s); err != nil {
			return nil, err
		}
		if s.Users == nil {
			s.Users = map[string]*Account{}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return s, nil
}

// saveLocked 用「临时文件 + rename」原子替换，权限 0600。
func (s *AccountStore) saveLocked() error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *AccountStore) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.Users)
}

func (s *AccountStore) Has(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.Users[name]
	return ok
}

func (s *AccountStore) Register(name, pass, invite, wantInvite string, signup bool) error {
	if !signup {
		return errSignupOff
	}
	if !userNameRE.MatchString(name) {
		return errBadUser
	}
	if len(pass) < 6 {
		return errBadPass
	}
	if wantInvite != "" && subtle.ConstantTimeCompare([]byte(invite), []byte(wantInvite)) != 1 {
		return errBadInvite
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.Users[name]; exists {
		return errUserTaken
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	hash, err := pbkdf2.Key(sha256.New, pass, salt, pbkdf2Iterations, sha256.Size)
	if err != nil {
		return err
	}
	s.Users[name] = &Account{
		Salt:    hex.EncodeToString(salt),
		Hash:    hex.EncodeToString(hash),
		Created: time.Now().Unix(),
	}
	if err := s.saveLocked(); err != nil {
		delete(s.Users, name)
		return err
	}
	return nil
}

func (s *AccountStore) Verify(name, pass string) bool {
	if name == "" || pass == "" || !userNameRE.MatchString(name) {
		return false
	}
	s.mu.Lock()
	a := s.Users[name]
	s.mu.Unlock()
	if a == nil {
		return false
	}
	salt, err := hex.DecodeString(a.Salt)
	if err != nil || len(salt) != 16 {
		return false
	}
	want, err := hex.DecodeString(a.Hash)
	if err != nil || len(want) != sha256.Size {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pass, salt, pbkdf2Iterations, sha256.Size)
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}
