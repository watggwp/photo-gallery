package main

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// URL layout
//
//	/s/{token}            public cover page of one event (token = random share link)
//	/s/{token}/all        that event's photos by day
//	/admin/{key}          owner's page: all events, copy/rotate links, upload
//	/admin/{key}/edit     edit one event (?path=) · /admin/{key}/trash  the trash
//	/img/{auth}/{k}/{sz}  images; auth is a share token (that event's visible photos only) or the admin key
//
// Guests can only reach events whose current token they hold. Folder names
// never appear in public URLs.
type Server struct {
	editMu  sync.Mutex // one edit at a time
	lib     *Library
	shares  *Shares
	index   []byte
	lanURLs []string // e.g. http://192.168.1.5:8080, used to build share links
}

func NewServer(lib *Library, shares *Shares, web fs.FS, lanURLs []string) http.Handler {
	sub, err := fs.Sub(web, "web")
	if err != nil {
		log.Fatal(err)
	}
	index, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		log.Fatal(err)
	}
	s := &Server{lib: lib, shares: shares, index: index, lanURLs: lanURLs}
	m := http.NewServeMux()

	// public, per event
	m.HandleFunc("GET /api/s/{token}", s.guest(s.eventInfo))
	m.HandleFunc("GET /api/s/{token}/feed", s.guest(s.feed))
	m.HandleFunc("GET /api/s/{token}/timeline", s.guest(s.timeline))
	m.HandleFunc("GET /img/{auth}/{key}/{size}", s.image)

	// owner only
	m.HandleFunc("GET /api/admin/{admin}/folders", s.admin(s.folders))
	m.HandleFunc("POST /api/admin/{admin}/rotate", s.admin(s.rotate))
	m.HandleFunc("POST /api/admin/{admin}/upload", s.admin(s.upload))
	m.HandleFunc("POST /api/admin/{admin}/mkdir", s.admin(s.mkdir))
	s.editRoutes(m)

	static := http.StripPrefix("/static/", http.FileServerFS(sub))
	m.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		static.ServeHTTP(w, r)
	})
	m.HandleFunc("GET /", s.root)
	return m
}

func writeJSON(w http.ResponseWriter, r *http.Request, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	var out io.Writer = w
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		defer gz.Close()
		out = gz
	}
	json.NewEncoder(out).Encode(v)
}

func httpError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	io.WriteString(w, msg)
}

func isLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return err == nil && ip != nil && ip.IsLoopback()
}

// root serves the single-page app. Opening "/" on the server machine itself
// goes straight to the owner's page; anyone else just sees "not found".
func (s *Server) root(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/" && isLoopback(r) {
		http.Redirect(w, r, "/admin/"+s.shares.Admin(), http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Referrer-Policy", "no-referrer") // don't leak tokens to other sites
	w.Write(s.index)
}

const linkGone = "ไม่พบงานนี้ หรือลิงก์ถูกเปลี่ยนแล้ว"

// guest resolves {token} to a folder path and passes it on.
func (s *Server) guest(h func(w http.ResponseWriter, r *http.Request, path string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.shares.Path(r.PathValue("token"))
		if !ok {
			httpError(w, 404, linkGone)
			return
		}
		h(w, r, p)
	}
}

func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.shares.IsAdmin(r.PathValue("admin")) {
			httpError(w, 404, "ไม่พบหน้านี้")
			return
		}
		h(w, r)
	}
}

// ---- public ----

func (s *Server) eventInfo(w http.ResponseWriter, r *http.Request, p string) {
	info, ok := s.lib.Folder(p)
	if !ok {
		httpError(w, 404, linkGone)
		return
	}
	// only what the cover needs: no paths, no other events
	writeJSON(w, r, map[string]any{"name": info.Title, "desc": info.Desc, "count": info.Count, "first": info.First, "last": info.Last})
}

func (s *Server) feed(w http.ResponseWriter, r *http.Request, p string) {
	q := r.URL.Query()
	seed, _ := strconv.ParseUint(q.Get("seed"), 10, 64)
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("n"))
	if size <= 0 || size > 200 {
		size = 30
	}
	photos, done, ok := s.lib.Feed(p, false, seed, max(0, page), size)
	if !ok {
		httpError(w, 404, linkGone)
		return
	}
	writeJSON(w, r, map[string]any{"photos": photos, "done": done})
}

func (s *Server) timeline(w http.ResponseWriter, r *http.Request, p string) {
	t, ok := s.lib.Timeline(p)
	if !ok {
		httpError(w, 404, linkGone)
		return
	}
	writeJSON(w, r, map[string]any{"name": t.Title, "days": t.Days})
}

// image serves /img/{auth}/{key}/w (cover wall), /t (thumbnail), /l (viewer size) and /o (original).
// A share token only unlocks photos of its own event. Keys change whenever a
// file changes, so responses can be cached forever.
func (s *Server) image(w http.ResponseWriter, r *http.Request) {
	p := s.lib.Lookup(r.PathValue("key"))
	if p == nil {
		http.NotFound(w, r)
		return
	}
	if auth := r.PathValue("auth"); !s.shares.IsAdmin(auth) {
		if folder, ok := s.shares.Path(auth); !ok || folder != p.Folder || p.Hidden {
			http.NotFound(w, r)
			return
		}
	}
	abs := s.lib.Abs(p)
	file := abs
	switch size := r.PathValue("size"); size {
	case "w", "t", "l":
		if err := s.lib.thumbs.Ensure(p, abs); err != nil {
			log.Printf("สร้างรูปย่อไม่ได้ %s: %v", p.Rel, err)
			httpError(w, 500, "สร้างรูปย่อไม่ได้")
			return
		}
		file = s.lib.thumbs.Path(p.Key, size)
	case "o":
		if r.URL.Query().Has("dl") {
			w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(p.Name))
		}
	default:
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// private: shared caches must not keep serving a photo after its link is rotated
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, filepath.Base(file), st.ModTime(), f)
}

// ---- owner ----

type adminEntry struct {
	IndexEntry
	Token string `json:"token"`
}

func (s *Server) folders(w http.ResponseWriter, r *http.Request) {
	idx := s.lib.Index()
	paths := make([]string, len(idx))
	for i, e := range idx {
		paths[i] = e.Path
	}
	tokens := s.shares.Tokens(paths)
	out := make([]adminEntry, len(idx))
	for i, e := range idx {
		out[i] = adminEntry{e, tokens[e.Path]}
	}
	writeJSON(w, r, map[string]any{"events": out, "urls": s.lanURLs})
}

func (s *Server) rotate(w http.ResponseWriter, r *http.Request) {
	p := normPath(r.URL.Query().Get("path"))
	if _, ok := s.lib.Folder(p); !ok || p == "" {
		httpError(w, 404, "ไม่พบงานนี้")
		return
	}
	t := s.shares.Rotate(p)
	log.Printf("เปลี่ยนลิงก์ของ \"%s\" แล้ว (ลิงก์เก่าใช้ไม่ได้)", p)
	writeJSON(w, r, map[string]string{"token": t})
}

// ---- uploads ----

func (s *Server) dirFor(rel string) (string, error) {
	rel = normPath(rel)
	if rel != "" {
		for _, seg := range strings.Split(rel, "/") {
			if err := validName(seg); err != nil {
				return "", err
			}
		}
	}
	dir := filepath.Join(s.lib.root, filepath.FromSlash(rel))
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return "", errors.New("ไม่พบโฟลเดอร์นี้")
	}
	return dir, nil
}

func uniqueFile(dir, name string) (*os.File, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 10000; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		f, err := os.OpenFile(filepath.Join(dir, n), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, err
	}
	return nil, errors.New("มีไฟล์ชื่อซ้ำมากเกินไป")
}

func cleanFileName(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(badChars, r) {
			return '_'
		}
		return r
	}, name)
	return strings.TrimLeft(strings.TrimSpace(name), ".")
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	dir, err := s.dirFor(r.URL.Query().Get("path"))
	if err != nil {
		httpError(w, 400, err.Error())
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		httpError(w, 400, "รูปแบบการอัปโหลดไม่ถูกต้อง")
		return
	}
	saved := 0
	var skipped []string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			httpError(w, 400, "อัปโหลดไม่สำเร็จ: "+err.Error())
			return
		}
		if part.FormName() != "files" || part.FileName() == "" {
			part.Close()
			continue
		}
		name := cleanFileName(part.FileName())
		if !isImage(name) || validName(name) != nil {
			skipped = append(skipped, part.FileName())
			part.Close()
			continue
		}
		f, err := uniqueFile(dir, name)
		if err != nil {
			httpError(w, 500, err.Error())
			return
		}
		_, err = io.Copy(f, part)
		cerr := f.Close()
		part.Close()
		if err != nil || cerr != nil {
			os.Remove(f.Name())
			httpError(w, 500, "บันทึกไฟล์ไม่สำเร็จ")
			return
		}
		saved++
	}
	if err := s.lib.Scan(); err != nil {
		log.Println("สแกนไม่สำเร็จ:", err)
	}
	writeJSON(w, r, map[string]any{"saved": saved, "skipped": skipped})
}

func (s *Server) mkdir(w http.ResponseWriter, r *http.Request) {
	var req struct{ Parent, Name string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		httpError(w, 400, "ข้อมูลไม่ถูกต้อง")
		return
	}
	parent, err := s.dirFor(req.Parent)
	if err != nil {
		httpError(w, 400, err.Error())
		return
	}
	// "งานแต่ง A/พิธีเช้า" creates a nested event in one go.
	var segs []string
	for _, seg := range strings.Split(strings.ReplaceAll(req.Name, "\\", "/"), "/") {
		if seg = strings.TrimSpace(seg); seg == "" {
			continue
		}
		if err := validName(seg); err != nil {
			httpError(w, 400, err.Error())
			return
		}
		segs = append(segs, seg)
	}
	if len(segs) == 0 {
		httpError(w, 400, "กรุณาใส่ชื่องาน")
		return
	}
	name := strings.Join(segs, "/")
	dir := filepath.Join(parent, filepath.FromSlash(name))
	if _, err := os.Stat(dir); err == nil {
		httpError(w, 409, "มีงานชื่อนี้อยู่แล้ว")
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		httpError(w, 500, "สร้างโฟลเดอร์ไม่สำเร็จ")
		return
	}
	s.lib.Scan()
	rel := name
	if p := normPath(req.Parent); p != "" {
		rel = p + "/" + name
	}
	writeJSON(w, r, map[string]string{"path": rel})
}
