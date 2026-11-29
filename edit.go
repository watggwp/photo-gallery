package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Owner-only editing. Edits that don't need to touch files (titles, captions,
// cover, dates, rotation, hiding) go to the MetaStore; the originals are never
// rewritten. Deleting moves files into <photos>/.trash/<id>/ (skipped by the
// scanner) so it can be undone from the trash page.

const trashDir = ".trash"

var trashID = regexp.MustCompile(`^[0-9-]{1,40}$`)

func (s *Server) editRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/admin/{admin}/event", s.admin(s.editInfo))
	m.HandleFunc("POST /api/admin/{admin}/event/update", s.admin(s.edit(s.updateEvent)))
	m.HandleFunc("POST /api/admin/{admin}/event/rename", s.admin(s.edit(s.renameEvent)))
	m.HandleFunc("POST /api/admin/{admin}/event/delete", s.admin(s.edit(s.deleteEvent)))
	m.HandleFunc("POST /api/admin/{admin}/photos/rotate", s.admin(s.edit(s.rotatePhotos)))
	m.HandleFunc("POST /api/admin/{admin}/photos/hide", s.admin(s.edit(s.hidePhotos)))
	m.HandleFunc("POST /api/admin/{admin}/photos/date", s.admin(s.edit(s.datePhotos)))
	m.HandleFunc("POST /api/admin/{admin}/photos/move", s.admin(s.edit(s.movePhotos)))
	m.HandleFunc("POST /api/admin/{admin}/photos/delete", s.admin(s.edit(s.deletePhotos)))
	m.HandleFunc("GET /api/admin/{admin}/trash", s.admin(s.listTrash))
	m.HandleFunc("POST /api/admin/{admin}/trash/restore", s.admin(s.edit(s.restoreTrash)))
	m.HandleFunc("POST /api/admin/{admin}/trash/purge", s.admin(s.edit(s.purgeTrash)))
}

// editReq is the JSON body of every edit call; each action uses the fields it needs.
type editReq struct {
	Path   string   `json:"path"`   // event folder
	Names  []string `json:"names"`  // photo file names in that folder
	Title  *string  `json:"title"`  // event/update
	Desc   *string  `json:"desc"`   // event/update
	Cover  *string  `json:"cover"`  // event/update: file name, "" = automatic
	Name   string   `json:"name"`   // event/rename: new folder name
	Deg    int      `json:"deg"`    // photos/rotate: 90, -90, 180
	Hidden bool     `json:"hidden"` // photos/hide
	Taken  int64    `json:"taken"`  // photos/date: set to this unix time
	Shift  int64    `json:"shift"`  // photos/date: or move by this many seconds
	Reset  bool     `json:"reset"`  // photos/date: or go back to the date in the file
	To     string   `json:"to"`     // photos/move: target event folder
	ID     string   `json:"id"`     // trash/restore, trash/purge ("" with purge = empty all)
}

// edit decodes the request, serialises all edits, and rescans afterwards so
// every page sees the result immediately.
func (s *Server) edit(h func(req editReq) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req editReq
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			httpError(w, 400, "ข้อมูลไม่ถูกต้อง")
			return
		}
		req.Path = normPath(req.Path)
		s.editMu.Lock()
		out, err := h(req)
		if serr := s.lib.Scan(); serr != nil {
			log.Println("สแกนไม่สำเร็จ:", serr)
		}
		s.editMu.Unlock()
		if err != nil {
			httpError(w, 400, err.Error())
			return
		}
		if out == nil {
			out = map[string]bool{"ok": true}
		}
		writeJSON(w, r, out)
	}
}

func (s *Server) editInfo(w http.ResponseWriter, r *http.Request) {
	p := normPath(r.URL.Query().Get("path"))
	info, ok := s.lib.Edit(p)
	if !ok {
		httpError(w, 404, "ไม่พบงานนี้")
		return
	}
	writeJSON(w, r, map[string]any{"event": info, "token": s.shares.Token(info.Path)})
}

// eventDir checks that path is an existing event folder (not the root).
func (s *Server) eventDir(p string) (string, error) {
	if p == "" {
		return "", errors.New("ไม่พบงานนี้")
	}
	return s.dirFor(p)
}

// selected resolves the requested file names to photos of the event.
func (s *Server) selected(req editReq) ([]*Photo, error) {
	if _, err := s.eventDir(req.Path); err != nil {
		return nil, err
	}
	if len(req.Names) == 0 {
		return nil, errors.New("ยังไม่ได้เลือกรูป")
	}
	found := s.lib.PhotosIn(req.Path, req.Names)
	out := make([]*Photo, 0, len(req.Names))
	for _, n := range req.Names {
		p, ok := found[n]
		if !ok {
			return nil, fmt.Errorf("ไม่พบรูป %s (อาจถูกย้ายหรือลบไปแล้ว)", n)
		}
		out = append(out, p)
	}
	return out, nil
}

func rels(ps []*Photo) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Rel
	}
	return out
}

// ---- event ----

func (s *Server) updateEvent(req editReq) (any, error) {
	if _, err := s.eventDir(req.Path); err != nil {
		return nil, err
	}
	if req.Title != nil && len(*req.Title) > 200 || req.Desc != nil && len(*req.Desc) > 2000 {
		return nil, errors.New("ข้อความยาวเกินไป")
	}
	if req.Cover != nil && *req.Cover != "" {
		if len(s.lib.PhotosIn(req.Path, []string{*req.Cover})) == 0 {
			return nil, errors.New("ไม่พบรูปที่เลือกเป็นรูปปก")
		}
	}
	s.lib.meta.UpdateEvent(req.Path, func(e *EventMeta) {
		if req.Title != nil {
			e.Title = strings.TrimSpace(*req.Title)
		}
		if req.Desc != nil {
			e.Desc = strings.TrimSpace(*req.Desc)
		}
		if req.Cover != nil {
			e.Cover = *req.Cover
		}
	})
	return nil, nil
}

// renameEvent renames the event folder. Share links, edits and cached
// thumbnails all follow, so nothing has to be regenerated or re-shared.
func (s *Server) renameEvent(req editReq) (any, error) {
	dir, err := s.eventDir(req.Path)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if err := validName(name); err != nil {
		return nil, err
	}
	newPath := name
	if parent := parentOf(req.Path); parent != "" {
		newPath = parent + "/" + name
	}
	if newPath == req.Path {
		return map[string]string{"path": newPath}, nil
	}
	newDir := filepath.Join(filepath.Dir(dir), name)
	// a case-only rename ("trip" -> "Trip") is the same folder on Windows
	if _, err := os.Stat(newDir); err == nil && !strings.EqualFold(newPath, req.Path) {
		return nil, errors.New("มีงานชื่อนี้อยู่แล้ว")
	}
	photos := s.lib.PhotosUnder(req.Path)
	if err := renameRetry(dir, newDir); err != nil {
		return nil, fmt.Errorf("เปลี่ยนชื่อไม่สำเร็จ (ไฟล์อาจถูกเปิดอยู่): %v", err)
	}
	moves := map[string]string{}
	for _, p := range photos {
		np, _ := underPrefix(p.Rel, req.Path, newPath)
		moves[p.Rel] = np
		s.lib.thumbs.Rekey(p.Key, makeKey(np, p.Size, p.Mtime, p.Rot))
	}
	s.lib.MoveCache(moves)
	s.lib.meta.RenameFolder(req.Path, newPath)
	s.shares.RenameFolder(req.Path, newPath)
	s.retargetTrash(req.Path, newPath)
	log.Printf("เปลี่ยนชื่องาน \"%s\" เป็น \"%s\"", req.Path, newPath)
	return map[string]string{"path": newPath}, nil
}

func (s *Server) deleteEvent(req editReq) (any, error) {
	dir, err := s.eventDir(req.Path)
	if err != nil {
		return nil, err
	}
	title := displayTitleOf(s.lib.meta.Event(req.Path), path.Base(req.Path))
	id, files, err := s.newTrash()
	if err != nil {
		return nil, err
	}
	if err := renameRetry(dir, filepath.Join(files, filepath.Base(dir))); err != nil {
		os.RemoveAll(filepath.Dir(files))
		return nil, fmt.Errorf("ลบไม่สำเร็จ (ไฟล์อาจถูกเปิดอยู่): %v", err)
	}
	s.writeTrashInfo(id, trashInfo{ID: id, When: time.Now().Unix(), Kind: "event", Path: req.Path, Title: title})
	s.shares.Revoke(req.Path) // the link dies with the event; a restore gets a new one
	log.Printf("ย้ายงาน \"%s\" ไปถังขยะ", req.Path)
	return nil, nil
}

func displayTitleOf(ev EventMeta, name string) string {
	if ev.Title != "" {
		return ev.Title
	}
	return name
}

// ---- photos ----

func (s *Server) rotatePhotos(req editReq) (any, error) {
	ps, err := s.selected(req)
	if err != nil {
		return nil, err
	}
	if req.Deg%90 != 0 {
		return nil, errors.New("หมุนได้ทีละ 90 องศา")
	}
	s.lib.meta.UpdatePhotos(rels(ps), func(_ string, m *PhotoMeta) { m.Rot = normRot(m.Rot + req.Deg) })
	return nil, nil
}

func (s *Server) hidePhotos(req editReq) (any, error) {
	ps, err := s.selected(req)
	if err != nil {
		return nil, err
	}
	s.lib.meta.UpdatePhotos(rels(ps), func(_ string, m *PhotoMeta) { m.Hidden = req.Hidden })
	return nil, nil
}

func (s *Server) datePhotos(req editReq) (any, error) {
	ps, err := s.selected(req)
	if err != nil {
		return nil, err
	}
	current := map[string]int64{}
	for _, p := range ps {
		current[p.Rel] = p.Taken.Unix()
	}
	switch {
	case req.Reset:
		s.lib.meta.UpdatePhotos(rels(ps), func(_ string, m *PhotoMeta) { m.Taken = 0 })
	case req.Shift != 0:
		s.lib.meta.UpdatePhotos(rels(ps), func(rel string, m *PhotoMeta) { m.Taken = current[rel] + req.Shift })
	case req.Taken > 0:
		s.lib.meta.UpdatePhotos(rels(ps), func(_ string, m *PhotoMeta) { m.Taken = req.Taken })
	default:
		return nil, errors.New("ยังไม่ได้ระบุวันที่")
	}
	return nil, nil
}

// movePhotos moves files to another event; their edits and thumbnails follow.
func (s *Server) movePhotos(req editReq) (any, error) {
	ps, err := s.selected(req)
	if err != nil {
		return nil, err
	}
	to := normPath(req.To)
	toDir, err := s.eventDir(to)
	if err != nil || to == req.Path {
		return nil, errors.New("เลือกงานปลายทางไม่ถูกต้อง")
	}
	moves := map[string]string{}
	for _, p := range ps {
		dst, err := uniquePath(toDir, p.Name)
		if err != nil {
			return nil, err
		}
		if err := renameRetry(s.lib.Abs(p), dst); err != nil {
			return nil, fmt.Errorf("ย้าย %s ไม่สำเร็จ: %v", p.Name, err)
		}
		nr := to + "/" + filepath.Base(dst)
		moves[p.Rel] = nr
		s.lib.thumbs.Rekey(p.Key, makeKey(nr, p.Size, p.Mtime, p.Rot))
	}
	s.lib.MoveCache(moves)
	s.lib.meta.MovePhotos(moves)
	return map[string]int{"moved": len(moves)}, nil
}

func (s *Server) deletePhotos(req editReq) (any, error) {
	ps, err := s.selected(req)
	if err != nil {
		return nil, err
	}
	id, files, err := s.newTrash()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, p := range ps {
		if err := renameRetry(s.lib.Abs(p), filepath.Join(files, p.Name)); err != nil {
			log.Printf("ย้าย %s ไปถังขยะไม่ได้: %v", p.Rel, err)
			continue
		}
		names = append(names, p.Name)
	}
	if len(names) == 0 {
		os.RemoveAll(filepath.Dir(files))
		return nil, errors.New("ลบไม่สำเร็จ (ไฟล์อาจถูกเปิดอยู่)")
	}
	title := displayTitleOf(s.lib.meta.Event(req.Path), path.Base(req.Path))
	s.writeTrashInfo(id, trashInfo{ID: id, When: time.Now().Unix(), Kind: "photos", Path: req.Path, Names: names, Title: title})
	return map[string]int{"deleted": len(names)}, nil
}

// ---- trash ----

type trashInfo struct {
	ID    string   `json:"id"`
	When  int64    `json:"when"`
	Kind  string   `json:"kind"` // "event" or "photos"
	Path  string   `json:"path"` // where the items came from
	Names []string `json:"names,omitempty"`
	Title string   `json:"title"`
	Files int      `json:"files"` // filled in when listing
}

func (s *Server) trashRoot() string { return filepath.Join(s.lib.root, trashDir) }

// newTrash makes <root>/.trash/<id>/files and returns the id and that folder.
func (s *Server) newTrash() (string, string, error) {
	id := time.Now().Format("20060102-150405.000000")
	id = strings.ReplaceAll(id, ".", "-")
	files := filepath.Join(s.trashRoot(), id, "files")
	if err := os.MkdirAll(files, 0o755); err != nil {
		return "", "", fmt.Errorf("สร้างถังขยะไม่ได้: %v", err)
	}
	return id, files, nil
}

func (s *Server) writeTrashInfo(id string, info trashInfo) {
	b, _ := json.MarshalIndent(info, "", "  ")
	if err := os.WriteFile(filepath.Join(s.trashRoot(), id, "info.json"), b, 0o644); err != nil {
		log.Println("บันทึกข้อมูลถังขยะไม่ได้:", err)
	}
}

func (s *Server) readTrash(id string) (trashInfo, error) {
	var info trashInfo
	if !trashID.MatchString(id) { // ids are only digits and dashes: no path tricks
		return info, errors.New("ไม่พบรายการนี้")
	}
	b, err := os.ReadFile(filepath.Join(s.trashRoot(), id, "info.json"))
	if err != nil {
		return info, errors.New("ไม่พบรายการนี้")
	}
	if err := json.Unmarshal(b, &info); err != nil {
		return info, errors.New("ข้อมูลถังขยะเสีย")
	}
	info.ID = id
	return info, nil
}

// retargetTrash points trashed items of a renamed folder at its new name, so
// restoring them doesn't bring the old folder back as a separate event.
func (s *Server) retargetTrash(from, to string) {
	entries, _ := os.ReadDir(s.trashRoot())
	for _, e := range entries {
		info, err := s.readTrash(e.Name())
		if err != nil {
			continue
		}
		if np, ok := underPrefix(info.Path, from, to); ok {
			info.Path = np
			s.writeTrashInfo(info.ID, info)
		}
	}
}

func (s *Server) listTrash(w http.ResponseWriter, r *http.Request) {
	out := []trashInfo{}
	entries, _ := os.ReadDir(s.trashRoot())
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := s.readTrash(e.Name())
		if err != nil {
			continue
		}
		filepath.WalkDir(filepath.Join(s.trashRoot(), e.Name(), "files"), func(_ string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && isImage(d.Name()) {
				info.Files++
			}
			return nil
		})
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b trashInfo) int { return int(b.When - a.When) })
	writeJSON(w, r, out)
}

// restoreTrash puts items back where they came from. If that name is taken in
// the meantime, the restored copy gets a "(2)" style name instead.
func (s *Server) restoreTrash(req editReq) (any, error) {
	info, err := s.readTrash(req.ID)
	if err != nil {
		return nil, err
	}
	files := filepath.Join(s.trashRoot(), info.ID, "files")
	target := filepath.Join(s.lib.root, filepath.FromSlash(info.Path))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return nil, err
	}
	restoredTo := info.Path
	switch info.Kind {
	case "event":
		dst, err := uniquePath(filepath.Dir(target), filepath.Base(target))
		if err != nil {
			return nil, err
		}
		if err := renameRetry(filepath.Join(files, filepath.Base(target)), dst); err != nil {
			return nil, fmt.Errorf("กู้คืนไม่สำเร็จ: %v", err)
		}
		restoredTo = path.Join(parentOf(info.Path), filepath.Base(dst))
		if restoredTo != info.Path { // landed under a new name: carry the old edits over
			s.lib.meta.RenameFolder(info.Path, restoredTo)
		}
	case "photos":
		if err := os.MkdirAll(target, 0o755); err != nil {
			return nil, err
		}
		moves := map[string]string{}
		for _, n := range info.Names {
			dst, err := uniquePath(target, n)
			if err != nil {
				return nil, err
			}
			if err := renameRetry(filepath.Join(files, n), dst); err != nil {
				return nil, fmt.Errorf("กู้คืน %s ไม่สำเร็จ: %v", n, err)
			}
			if b := filepath.Base(dst); b != n {
				moves[info.Path+"/"+n] = info.Path + "/" + b
			}
		}
		s.lib.meta.MovePhotos(moves)
	}
	os.RemoveAll(filepath.Join(s.trashRoot(), info.ID))
	return map[string]string{"path": restoredTo}, nil
}

// purgeTrash deletes one trash entry, or everything when id is "", for good.
func (s *Server) purgeTrash(req editReq) (any, error) {
	var ids []string
	if req.ID == "" {
		entries, _ := os.ReadDir(s.trashRoot())
		for _, e := range entries {
			if e.IsDir() {
				ids = append(ids, e.Name())
			}
		}
	} else {
		if _, err := s.readTrash(req.ID); err != nil {
			return nil, err
		}
		ids = []string{req.ID}
	}
	for _, id := range ids {
		if err := os.RemoveAll(filepath.Join(s.trashRoot(), id)); err != nil {
			return nil, fmt.Errorf("ลบถาวรไม่สำเร็จ: %v", err)
		}
	}
	// drop edits of things that are now gone for good
	s.lib.meta.Forget(func(p string) bool {
		_, err := os.Stat(filepath.Join(s.lib.root, filepath.FromSlash(p)))
		return errors.Is(err, fs.ErrNotExist)
	})
	return map[string]int{"purged": len(ids)}, nil
}

// ---- file helpers ----

// uniquePath returns dir/name, or "name (2).ext" etc. if that is taken.
func uniquePath(dir, name string) (string, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 10000; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		p := filepath.Join(dir, n)
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			return p, nil
		}
	}
	return "", errors.New("มีไฟล์ชื่อซ้ำมากเกินไป")
}

// renameRetry retries briefly: on Windows a file being read (e.g. while its
// thumbnail is generated) can't be moved for a moment.
func renameRetry(from, to string) error {
	var err error
	for i := 0; i < 8; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(time.Duration(100*(i+1)) * time.Millisecond)
	}
	return err
}
