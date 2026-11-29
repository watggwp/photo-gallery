package main

import (
	"encoding/json"
	"log"
	"os"
	"strings"
	"sync"
)

// MetaStore keeps the owner's edits separate from the photo files, so the
// originals are never rewritten: display titles, captions, cover choice,
// and per-photo date fixes, extra rotation and hiding. Saved in data/meta.json.
type MetaStore struct {
	file string

	mu     sync.Mutex
	events map[string]EventMeta // folder path -> edits
	photos map[string]PhotoMeta // photo path (relative to the photo root) -> edits
}

type EventMeta struct {
	Title string `json:"title,omitempty"` // shown instead of the folder name
	Desc  string `json:"desc,omitempty"`  // caption under the title
	Cover string `json:"cover,omitempty"` // file name of the cover photo
}

type PhotoMeta struct {
	Taken  int64 `json:"taken,omitempty"`  // replaces the EXIF/file date (unix seconds)
	Rot    int   `json:"rot,omitempty"`    // extra clockwise rotation: 0, 90, 180 or 270
	Hidden bool  `json:"hidden,omitempty"` // kept, but guests don't see it
}

type metaFile struct {
	Events map[string]EventMeta `json:"events"`
	Photos map[string]PhotoMeta `json:"photos"`
}

func LoadMeta(file string) *MetaStore {
	m := &MetaStore{file: file, events: map[string]EventMeta{}, photos: map[string]PhotoMeta{}}
	b, err := os.ReadFile(file)
	if err != nil {
		return m
	}
	var f metaFile
	if err := json.Unmarshal(b, &f); err != nil {
		log.Fatalf("อ่าน %s ไม่ได้: %v", file, err) // don't silently drop the owner's edits
	}
	if f.Events != nil {
		m.events = f.Events
	}
	if f.Photos != nil {
		m.photos = f.Photos
	}
	return m
}

func (m *MetaStore) saveLocked() {
	b, _ := json.MarshalIndent(metaFile{m.events, m.photos}, "", "  ")
	tmp := m.file + ".tmp"
	err := os.WriteFile(tmp, b, 0o600)
	if err == nil {
		err = os.Rename(tmp, m.file)
	}
	if err != nil {
		log.Println("บันทึกการแก้ไขไม่ได้:", err)
	}
}

func (m *MetaStore) Event(path string) EventMeta {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.events[path]
}

func (m *MetaStore) Photo(rel string) PhotoMeta {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.photos[rel]
}

func (m *MetaStore) UpdateEvent(path string, fn func(*EventMeta)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.events[path]
	fn(&e)
	if e == (EventMeta{}) {
		delete(m.events, path)
	} else {
		m.events[path] = e
	}
	m.saveLocked()
}

func (m *MetaStore) UpdatePhotos(rels []string, fn func(rel string, p *PhotoMeta)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rel := range rels {
		p := m.photos[rel]
		fn(rel, &p)
		if p == (PhotoMeta{}) {
			delete(m.photos, rel)
		} else {
			m.photos[rel] = p
		}
	}
	m.saveLocked()
}

// MovePhotos carries edits along when files are moved or renamed (old -> new path).
func (m *MetaStore) MovePhotos(moves map[string]string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for from, to := range moves {
		if p, ok := m.photos[from]; ok {
			delete(m.photos, from)
			m.photos[to] = p
		}
	}
	m.saveLocked()
}

// RenameFolder carries edits along when a folder (and everything under it) is renamed.
func (m *MetaStore) RenameFolder(from, to string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for p, e := range m.events {
		if np, ok := underPrefix(p, from, to); ok {
			delete(m.events, p)
			m.events[np] = e
		}
	}
	for p, ph := range m.photos {
		if np, ok := underPrefix(p, from, to); ok {
			delete(m.photos, p)
			m.photos[np] = ph
		}
	}
	m.saveLocked()
}

// Forget drops edits for paths that no longer exist (after emptying the trash).
func (m *MetaStore) Forget(gone func(path string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for p := range m.events {
		if gone(p) {
			delete(m.events, p)
		}
	}
	for p := range m.photos {
		if gone(p) {
			delete(m.photos, p)
		}
	}
	m.saveLocked()
}

// underPrefix maps p from folder `from` to folder `to` if p is that folder or inside it.
func underPrefix(p, from, to string) (string, bool) {
	if p == from {
		return to, true
	}
	if strings.HasPrefix(p, from+"/") {
		return to + p[len(from):], true
	}
	return "", false
}
