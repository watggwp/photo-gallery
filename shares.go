package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"log"
	"os"
	"sync"
)

// Shares holds the secret links. Each event (folder) gets a random token, so
// its public URL is /s/<token> and reveals nothing about the folder name.
// Rotating a token makes the old link (and its image URLs) stop working at once.
// The owner's pages live under /admin/<admin key>.
type Shares struct {
	file string

	mu      sync.Mutex
	admin   string
	tokens  map[string]string // folder path -> token
	byToken map[string]string // token -> folder path
}

type sharesFile struct {
	Admin  string            `json:"admin"`
	Tokens map[string]string `json:"tokens"`
}

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func LoadShares(file string) *Shares {
	s := &Shares{file: file, tokens: map[string]string{}, byToken: map[string]string{}}
	if b, err := os.ReadFile(file); err == nil {
		var f sharesFile
		if err := json.Unmarshal(b, &f); err != nil {
			log.Fatalf("อ่าน %s ไม่ได้: %v", file, err) // don't silently replace everyone's links
		}
		s.admin = f.Admin
		for p, t := range f.Tokens {
			s.tokens[p] = t
			s.byToken[t] = p
		}
	}
	if s.admin == "" {
		s.admin = randomToken(18)
		s.mu.Lock()
		s.saveLocked()
		s.mu.Unlock()
	}
	return s
}

func (s *Shares) saveLocked() {
	b, _ := json.MarshalIndent(sharesFile{s.admin, s.tokens}, "", "  ")
	tmp := s.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		err = os.Rename(tmp, s.file)
		if err != nil {
			log.Println("บันทึกลิงก์ไม่ได้:", err)
		}
	} else {
		log.Println("บันทึกลิงก์ไม่ได้:", err)
	}
}

func (s *Shares) Admin() string { return s.admin }

func (s *Shares) IsAdmin(key string) bool {
	return key != "" && subtle.ConstantTimeCompare([]byte(key), []byte(s.admin)) == 1
}

// Token returns the folder's share token, creating one the first time.
func (s *Shares) Token(path string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tokens[path]; ok {
		return t
	}
	t := randomToken(12)
	s.tokens[path], s.byToken[t] = t, path
	s.saveLocked()
	return t
}

// Tokens returns tokens for many folders at once, saving only once.
func (s *Shares) Tokens(paths []string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(paths))
	changed := false
	for _, p := range paths {
		t, ok := s.tokens[p]
		if !ok {
			t = randomToken(12)
			s.tokens[p], s.byToken[t] = t, p
			changed = true
		}
		out[p] = t
	}
	if changed {
		s.saveLocked()
	}
	return out
}

// Path resolves a share token to its folder.
func (s *Shares) Path(token string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.byToken[token]
	return p, ok
}

// Rotate replaces the folder's token; the old one stops working immediately.
func (s *Shares) Rotate(path string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.tokens[path]; ok {
		delete(s.byToken, old)
	}
	t := randomToken(12)
	s.tokens[path], s.byToken[t] = t, path
	s.saveLocked()
	return t
}

// RenameFolder keeps share links working when an event folder is renamed:
// the folder and everything under it keep their tokens.
func (s *Shares) RenameFolder(from, to string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for p, t := range s.tokens {
		if np, ok := underPrefix(p, from, to); ok {
			delete(s.tokens, p)
			s.tokens[np], s.byToken[t] = t, np
		}
	}
	s.saveLocked()
}

// Revoke kills the links of a folder and everything under it (event deleted).
func (s *Shares) Revoke(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for p, t := range s.tokens {
		if _, ok := underPrefix(p, path, path); ok {
			delete(s.tokens, p)
			delete(s.byToken, t)
		}
	}
	s.saveLocked()
}
