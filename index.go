package main

import (
	"crypto/sha1"
	"encoding/binary"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"log"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gen2brain/heic"
	"github.com/rwcarlsen/goexif/exif"
	_ "golang.org/x/image/webp"
)

var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
	".heic": true, ".heif": true, // iPhone
}

func isImage(name string) bool { return imageExts[strings.ToLower(filepath.Ext(name))] }

func isHEIC(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".heic" || ext == ".heif"
}

// readHEICMeta reads size and capture date of an iPhone photo. The HEIC decoder
// already turns the picture upright, so Orient stays 1 (no second rotation).
func readHEICMeta(f *os.File, m *meta, rel string) {
	cfg, err := heic.DecodeConfig(f)
	if err != nil {
		log.Printf("อ่านรูป HEIC ไม่ได้ %s: %v", rel, err)
		return
	}
	m.W, m.H = cfg.Width, cfg.Height
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return
	}
	if ex, err := heic.DecodeExif(f); err == nil {
		s := ex.DateTimeOriginal
		if s == "" {
			s = ex.DateTime
		}
		if t, err := time.ParseInLocation("2006:01:02 15:04:05", strings.TrimSpace(s), time.Local); err == nil && t.Year() > 1970 {
			m.Taken = t.Unix()
		}
	}
}

// Photo is one image file in the library. Paths use "/" regardless of OS.
type Photo struct {
	Key    string // changes whenever the file changes; used in image URLs
	Rel    string // path relative to the library root
	Folder string // folder relative to the root ("" = root)
	Name   string
	Size   int64
	Mtime  int64
	W, H   int // display size, after EXIF orientation
	Orient int
	Taken  time.Time
	Day    string // YYYY-MM-DD, local time
}

// meta is what we cache per file so a rescan doesn't have to reopen unchanged files.
type meta struct {
	Size, Mtime  int64
	W, H, Orient int
	Taken        int64 // unix seconds from EXIF; 0 = unknown
}

type Folder struct {
	Path, Name, Parent string
	Photos             []*Photo // sorted by time taken
	Children           []*Folder
}

type Library struct {
	root, dataDir string
	thumbs        *ThumbStore

	mu      sync.RWMutex
	folders map[string]*Folder
	byKey   map[string]*Photo

	scanMu sync.Mutex
	cache  map[string]meta // guarded by scanMu
}

func NewLibrary(root, dataDir string) *Library {
	l := &Library{
		root:    root,
		dataDir: dataDir,
		folders: map[string]*Folder{"": {}},
		byKey:   map[string]*Photo{},
		cache:   map[string]meta{},
		thumbs:  NewThumbStore(filepath.Join(dataDir, "thumbs")),
	}
	l.loadCache()
	return l
}

func (l *Library) Abs(p *Photo) string { return filepath.Join(l.root, filepath.FromSlash(p.Rel)) }

func (l *Library) cachePath() string { return filepath.Join(l.dataDir, "index.gob") }

func (l *Library) loadCache() {
	f, err := os.Open(l.cachePath())
	if err != nil {
		return
	}
	defer f.Close()
	var m map[string]meta
	if gob.NewDecoder(f).Decode(&m) == nil {
		l.cache = m
	}
}

func (l *Library) saveCache() {
	tmp := l.cachePath() + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		log.Println("บันทึก cache ไม่ได้:", err)
		return
	}
	err = gob.NewEncoder(f).Encode(l.cache)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, l.cachePath())
	}
	if err != nil {
		log.Println("บันทึก cache ไม่ได้:", err)
	}
}

func parentOf(rel string) string {
	d := path.Dir(rel)
	if d == "." || d == "/" {
		return ""
	}
	return d
}

func makeKey(rel string, size, mtime int64) string {
	h := sha1.New()
	io.WriteString(h, rel)
	binary.Write(h, binary.LittleEndian, size)
	binary.Write(h, binary.LittleEndian, mtime)
	return hex.EncodeToString(h.Sum(nil)[:8])
}

type candidate struct {
	abs, rel    string
	size, mtime int64
}

// Scan walks the photo folder and rebuilds the in-memory index. Unchanged files
// are served from the cache, so rescans are cheap.
func (l *Library) Scan() error {
	l.scanMu.Lock()
	defer l.scanMu.Unlock()

	folders := map[string]*Folder{"": {}}
	var files []candidate
	err := filepath.WalkDir(l.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == l.root {
				return err
			}
			return nil // skip unreadable entries
		}
		rel, rerr := filepath.Rel(l.root, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			folders[rel] = &Folder{Path: rel, Name: name, Parent: parentOf(rel)}
			return nil
		}
		if !d.Type().IsRegular() || !isImage(name) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		files = append(files, candidate{p, rel, info.Size(), info.ModTime().UnixNano()})
		return nil
	})
	if err != nil {
		return err
	}

	metas := make([]meta, len(files))
	var todo []int
	for i, c := range files {
		if m, ok := l.cache[c.rel]; ok && m.Size == c.size && m.Mtime == c.mtime {
			metas[i] = m
		} else {
			todo = append(todo, i)
		}
	}
	if len(todo) > 0 {
		log.Printf("กำลังอ่านข้อมูลรูปใหม่ %d รูป...", len(todo))
		ch := make(chan int)
		var wg sync.WaitGroup
		for range runtime.NumCPU() {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range ch {
					metas[i] = readMeta(files[i])
				}
			}()
		}
		for _, i := range todo {
			ch <- i
		}
		close(ch)
		wg.Wait()
	}

	newCache := make(map[string]meta, len(files))
	byKey := make(map[string]*Photo, len(files))
	for i, c := range files {
		m := metas[i]
		newCache[c.rel] = m // unreadable files are cached too, so we don't retry them every scan
		if m.W == 0 || m.H == 0 {
			continue
		}
		taken := time.Unix(0, c.mtime)
		if m.Taken != 0 {
			taken = time.Unix(m.Taken, 0)
		}
		p := &Photo{
			Key: makeKey(c.rel, c.size, c.mtime), Rel: c.rel, Folder: parentOf(c.rel), Name: path.Base(c.rel),
			Size: c.size, Mtime: c.mtime, W: m.W, H: m.H, Orient: m.Orient,
			Taken: taken, Day: taken.Format("2006-01-02"),
		}
		f := folders[p.Folder]
		if f == nil {
			continue
		}
		f.Photos = append(f.Photos, p)
		byKey[p.Key] = p
	}
	for _, f := range folders {
		if f.Path != "" {
			if parent := folders[f.Parent]; parent != nil {
				parent.Children = append(parent.Children, f)
			}
		}
		slices.SortFunc(f.Photos, func(a, b *Photo) int {
			if c := a.Taken.Compare(b.Taken); c != 0 {
				return c
			}
			return strings.Compare(a.Name, b.Name)
		})
	}
	for _, f := range folders {
		slices.SortFunc(f.Children, func(a, b *Folder) int { return strings.Compare(a.Name, b.Name) })
	}

	l.mu.Lock()
	oldCount := len(l.byKey)
	l.folders, l.byKey = folders, byKey
	l.mu.Unlock()

	changed := len(todo) > 0 || len(newCache) != len(l.cache)
	l.cache = newCache
	if changed {
		l.saveCache()
	}
	if changed || oldCount != len(byKey) {
		log.Printf("ในคลังมี %d รูป, %d โฟลเดอร์", len(byKey), len(folders)-1)
	}

	jobs := make([]thumbJob, 0, len(byKey))
	for _, p := range byKey {
		jobs = append(jobs, thumbJob{p, l.Abs(p)})
	}
	l.thumbs.wg.Add(1)
	go func() { defer l.thumbs.wg.Done(); l.thumbs.Warm(jobs, changed) }()
	return nil
}

func readMeta(c candidate) (m meta) {
	m = meta{Size: c.size, Mtime: c.mtime, Orient: 1}
	defer func() {
		if r := recover(); r != nil { // a corrupt EXIF block shouldn't take the server down
			log.Printf("อ่าน EXIF ไม่ได้ %s: %v", c.rel, r)
		}
	}()
	f, err := os.Open(c.abs)
	if err != nil {
		return m
	}
	defer f.Close()
	if isHEIC(c.rel) {
		readHEICMeta(f, &m, c.rel)
		return m
	}
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		log.Printf("อ่านรูปไม่ได้ %s: %v", c.rel, err)
		return m
	}
	m.W, m.H = cfg.Width, cfg.Height
	if _, err := f.Seek(0, io.SeekStart); err == nil {
		if x, err := exif.Decode(f); err == nil {
			if tag, err := x.Get(exif.Orientation); err == nil {
				if o, err := tag.Int(0); err == nil && o >= 1 && o <= 8 {
					m.Orient = o
				}
			}
			if t, err := x.DateTime(); err == nil && t.Year() > 1970 {
				m.Taken = t.Unix()
			}
		}
	}
	if m.Orient >= 5 { // rotated 90°: width and height swap
		m.W, m.H = m.H, m.W
	}
	return m
}

// ---- queries ----

type PhotoJSON struct {
	K string `json:"k"`
	W int    `json:"w"`
	H int    `json:"h"`
	D string `json:"d"`
	N string `json:"n"`
}

func (p *Photo) JSON() PhotoJSON { return PhotoJSON{p.Key, p.W, p.H, p.Day, p.Name} }

type Crumb struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type FolderCard struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Count   int    `json:"count"`
	Folders int    `json:"folders"`
	Cover   string `json:"cover"`
}

type FolderInfo struct {
	Path       string       `json:"path"`
	Name       string       `json:"name"`
	Crumbs     []Crumb      `json:"crumbs"`
	Count      int          `json:"count"` // photos directly in this folder
	Total      int          `json:"total"` // including all subfolders
	First      string       `json:"first"` // first day (YYYY-MM-DD), including subfolders
	Last       string       `json:"last"`
	Subfolders []FolderCard `json:"subfolders"`
}

// walkPhotos visits the folder's own photos and, if deep, those of every subfolder.
func walkPhotos(f *Folder, deep bool, fn func(*Photo)) {
	for _, p := range f.Photos {
		fn(p)
	}
	if deep {
		for _, c := range f.Children {
			walkPhotos(c, true, fn)
		}
	}
}

type DayGroup struct {
	Day    string      `json:"day"`
	Photos []PhotoJSON `json:"photos"`
}

type Timeline struct {
	Path   string     `json:"path"`
	Name   string     `json:"name"`
	Crumbs []Crumb    `json:"crumbs"`
	Days   []DayGroup `json:"days"`
}

func normPath(p string) string { return strings.Trim(strings.ReplaceAll(p, "\\", "/"), "/") }

func (l *Library) crumbs(f *Folder) []Crumb {
	var out []Crumb
	for cur := f; cur != nil && cur.Path != ""; cur = l.folders[cur.Parent] {
		out = append(out, Crumb{cur.Name, cur.Path})
	}
	out = append(out, Crumb{"หน้าแรก", ""})
	slices.Reverse(out)
	return out
}

// cover picks a photo for a folder card: the middle photo of the folder,
// or of the first subfolder that has photos.
func cover(f *Folder, depth int) string {
	if len(f.Photos) > 0 {
		return f.Photos[len(f.Photos)/2].Key
	}
	if depth > 8 {
		return ""
	}
	for _, c := range f.Children {
		if k := cover(c, depth+1); k != "" {
			return k
		}
	}
	return ""
}

func (l *Library) Folder(p string) (FolderInfo, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	f, ok := l.folders[normPath(p)]
	if !ok {
		return FolderInfo{}, false
	}
	info := FolderInfo{Path: f.Path, Name: f.Name, Crumbs: l.crumbs(f), Count: len(f.Photos), Subfolders: []FolderCard{}}
	for _, c := range f.Children {
		info.Subfolders = append(info.Subfolders, FolderCard{c.Path, c.Name, len(c.Photos), len(c.Children), cover(c, 0)})
	}
	walkPhotos(f, true, func(*Photo) { info.Total++ })
	if n := len(f.Photos); n > 0 { // photos are sorted by time taken
		info.First, info.Last = f.Photos[0].Day, f.Photos[n-1].Day
	}
	return info, true
}

// IndexEntry is one event on the owner's index page. Every folder, nested or
// not, is its own event: only its own photos count.
type IndexEntry struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Parent string `json:"parent"`
	Count  int    `json:"count"`
	Cover  string `json:"cover"`
	First  string `json:"first"`
	Last   string `json:"last"`
}

func (l *Library) Index() []IndexEntry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]IndexEntry, 0, len(l.folders))
	for _, f := range l.folders {
		if f.Path == "" {
			continue
		}
		e := IndexEntry{Path: f.Path, Name: f.Name, Parent: f.Parent, Count: len(f.Photos)}
		if n := len(f.Photos); n > 0 {
			e.Cover = f.Photos[n/2].Key
			e.First, e.Last = f.Photos[0].Day, f.Photos[n-1].Day
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b IndexEntry) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// Feed returns one page of the folder's photos in a random order fixed by seed.
// Paging through the same seed never repeats a photo; done reports the last page.
// deep also includes photos from subfolders.
func (l *Library) Feed(p string, deep bool, seed uint64, page, size int) (photos []PhotoJSON, done bool, ok bool) {
	l.mu.RLock()
	f, ok := l.folders[normPath(p)]
	var all []*Photo
	if ok {
		walkPhotos(f, deep, func(ph *Photo) { all = append(all, ph) })
	}
	l.mu.RUnlock()
	if !ok {
		return nil, true, false
	}
	r := rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15))
	r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	start := min(page*size, len(all))
	end := min(start+size, len(all))
	photos = make([]PhotoJSON, 0, end-start)
	for _, ph := range all[start:end] {
		photos = append(photos, ph.JSON())
	}
	return photos, end >= len(all), true
}

func (l *Library) Timeline(p string) (Timeline, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	f, ok := l.folders[normPath(p)]
	if !ok {
		return Timeline{}, false
	}
	t := Timeline{Path: f.Path, Name: f.Name, Crumbs: l.crumbs(f), Days: []DayGroup{}}
	for _, ph := range f.Photos {
		if n := len(t.Days); n == 0 || t.Days[n-1].Day != ph.Day {
			t.Days = append(t.Days, DayGroup{Day: ph.Day})
		}
		d := &t.Days[len(t.Days)-1]
		d.Photos = append(d.Photos, ph.JSON())
	}
	return t, true
}

func (l *Library) Lookup(key string) *Photo {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.byKey[key]
}

func (l *Library) Stats() (photos, folders int) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return len(l.byKey), len(l.folders) - 1
}

// ---- path validation for uploads / new folders ----

const badChars = `<>:"\|?*`

func validName(s string) error {
	switch {
	case s == "" || s == "." || s == "..":
		return fmt.Errorf("ชื่อไม่ถูกต้อง")
	case strings.HasPrefix(s, "."):
		return fmt.Errorf("ชื่อห้ามขึ้นต้นด้วยจุด")
	case strings.HasSuffix(s, ".") || strings.HasSuffix(s, " "):
		return fmt.Errorf("ชื่อห้ามลงท้ายด้วยจุดหรือช่องว่าง")
	case strings.ContainsAny(s, badChars+"/"):
		return fmt.Errorf("ชื่อห้ามมีอักขระ %s", badChars)
	case len(s) > 200:
		return fmt.Errorf("ชื่อยาวเกินไป")
	}
	for _, r := range s {
		if r < 32 {
			return fmt.Errorf("ชื่อมีอักขระที่ใช้ไม่ได้")
		}
	}
	return nil
}
