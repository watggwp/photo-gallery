package main

import (
	"image"
	"image/jpeg"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gen2brain/heic"
	"golang.org/x/image/draw"
)

const (
	wallMax  = 480  // longest side of the small images on the moving cover wall
	thumbMax = 720  // longest side of the grid thumbnail
	largeMax = 2048 // longest side of the viewer image
)

// sizes produced for every photo: w (cover wall), t (grid), l (viewer)
var sizes = []string{"w", "t", "l"}

var heicSem = make(chan struct{}, 2)

// ThumbStore creates and caches resized JPEGs on disk:
// data/thumbs/ab/abcdef0123456789_w.jpg (cover wall), _t.jpg (grid) and _l.jpg (viewer).
type ThumbStore struct {
	dir      string
	workers  int           // background generation runs this many photos at once
	sem      chan struct{} // caps all concurrent decodes (background + page requests)
	mu       sync.Mutex
	inflight map[string]*call
	warming  atomic.Bool
	wg       sync.WaitGroup // tracks background warm passes
}

type call struct {
	done chan struct{}
	err  error
}

type thumbJob struct {
	p   *Photo
	abs string
}

func NewThumbStore(dir string) *ThumbStore {
	t := &ThumbStore{dir: dir, inflight: map[string]*call{}}
	t.SetWorkers(max(1, runtime.NumCPU()-1))
	return t
}

// SetWorkers sets how many photos are processed at once (see planMemory).
// Call it before the first scan. Page requests may add one more on top.
func (t *ThumbStore) SetWorkers(n int) {
	t.workers = max(1, n)
	t.sem = make(chan struct{}, t.workers+1)
	heicSem = make(chan struct{}, min(2, t.workers)) // HEIC decoding is the hungriest
}

func (t *ThumbStore) Path(key, size string) string {
	return filepath.Join(t.dir, key[:2], key+"_"+size+".jpg")
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func (t *ThumbStore) has(key string) bool {
	for _, s := range sizes {
		if !exists(t.Path(key, s)) {
			return false
		}
	}
	return true
}

// Ensure makes sure every size exists, generating them at most once even if
// many requests ask for the same photo at the same time.
func (t *ThumbStore) Ensure(p *Photo, abs string) error {
	if t.has(p.Key) {
		return nil
	}
	t.mu.Lock()
	if c, ok := t.inflight[p.Key]; ok {
		t.mu.Unlock()
		<-c.done
		return c.err
	}
	c := &call{done: make(chan struct{})}
	t.inflight[p.Key] = c
	t.mu.Unlock()

	t.sem <- struct{}{}
	if exists(t.Path(p.Key, "t")) && exists(t.Path(p.Key, "l")) {
		// made by an older version without the wall size: derive it from the
		// thumbnail instead of decoding the original again
		c.err = deriveWall(t.Path(p.Key, "t"), t.Path(p.Key, "w"))
	} else {
		c.err = generate(abs, p.Orient, p.Rot, func(size string) string { return t.Path(p.Key, size) })
	}
	<-t.sem

	t.mu.Lock()
	delete(t.inflight, p.Key)
	t.mu.Unlock()
	close(c.done)
	return c.err
}

// Warm pre-generates missing thumbnails in the background so browsing is instant.
func (t *ThumbStore) Warm(jobs []thumbJob, prune bool) {
	if !t.warming.CompareAndSwap(false, true) {
		return // another warm pass is running; the next rescan will pick up the rest
	}
	defer t.warming.Store(false)

	if prune {
		valid := make(map[string]bool, len(jobs))
		for _, j := range jobs {
			valid[j.p.Key] = true
		}
		t.prune(valid)
	}

	var missing []thumbJob
	for _, j := range jobs {
		if !t.has(j.p.Key) {
			missing = append(missing, j)
		}
	}
	if len(missing) == 0 {
		return
	}
	log.Printf("กำลังสร้างรูปย่อ %d รูป (ระหว่างนี้เปิดเว็บได้เลย)...", len(missing))
	start := time.Now()
	ch := make(chan thumbJob)
	var wg sync.WaitGroup
	var failed atomic.Int32
	for range t.workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				if err := t.Ensure(j.p, j.abs); err != nil {
					failed.Add(1)
					log.Printf("สร้างรูปย่อไม่ได้ %s: %v", j.p.Rel, err)
				}
			}
		}()
	}
	for _, j := range missing {
		ch <- j
	}
	close(ch)
	wg.Wait()
	debug.FreeOSMemory() // hand the decode buffers back to the system right away
	log.Printf("สร้างรูปย่อเสร็จ %d รูป ใช้เวลา %v", len(missing)-int(failed.Load()), time.Since(start).Round(time.Second))
}

// prune deletes cached thumbnails whose source photo is gone or has changed.
func (t *ThumbStore) prune(valid map[string]bool) {
	filepath.WalkDir(t.dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		key, _, ok := strings.Cut(name, "_")
		if strings.HasPrefix(name, "tmp-") || (ok && !valid[key]) {
			os.Remove(p)
		}
		return nil
	})
}

func deriveWall(thumbPath, wallPath string) error {
	f, err := os.Open(thumbPath)
	if err != nil {
		return err
	}
	img, err := jpeg.Decode(f)
	f.Close()
	if err != nil {
		return err
	}
	b := img.Bounds()
	ww, wh := fit(b.Dx(), b.Dy(), wallMax)
	return writeJPEG(wallPath, scaleTo(img, ww, wh, draw.CatmullRom), 72)
}

func generate(src string, orient, rot int, out func(size string) string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	var img image.Image
	if isHEIC(src) {
		// HEIC runs through a WASM decoder that needs a lot of memory per image,
		// so only a couple run at once.
		heicSem <- struct{}{}
		img, err = heic.Decode(f)
		<-heicSem
	} else {
		img, _, err = image.Decode(f)
	}
	f.Close()
	if err != nil {
		return err
	}
	// Resize first, then rotate: rotating the small image is much cheaper.
	b := img.Bounds()
	lw, lh := fit(b.Dx(), b.Dy(), largeMax)
	large := applyOrientation(scaleTo(img, lw, lh, draw.BiLinear), orient)
	large = applyOrientation(large, rotToOrientation[rot]) // the owner's extra rotation
	tw, th := fit(large.Bounds().Dx(), large.Bounds().Dy(), thumbMax)
	thumb := scaleTo(large, tw, th, draw.CatmullRom)
	ww, wh := fit(tw, th, wallMax)
	wall := scaleTo(thumb, ww, wh, draw.CatmullRom)
	if err := writeJPEG(out("l"), large, 80); err != nil {
		return err
	}
	if err := writeJPEG(out("w"), wall, 72); err != nil {
		return err
	}
	return writeJPEG(out("t"), thumb, 80) // written last: its presence means the set is complete
}

// rotToOrientation maps a clockwise rotation to the matching EXIF orientation value.
var rotToOrientation = map[int]int{0: 1, 90: 6, 180: 3, 270: 8}

// Rekey renames a photo's cached images when only its key changed (file
// moved or renamed), so they don't have to be generated again.
func (t *ThumbStore) Rekey(from, to string) {
	if from == to {
		return
	}
	for _, s := range sizes {
		dst := t.Path(to, s)
		if os.MkdirAll(filepath.Dir(dst), 0o755) == nil {
			os.Rename(t.Path(from, s), dst)
		}
	}
}

func fit(w, h, limit int) (int, int) {
	if w <= limit && h <= limit {
		return w, h
	}
	if w >= h {
		return limit, max(1, int(math.Round(float64(h)*float64(limit)/float64(w))))
	}
	return max(1, int(math.Round(float64(w)*float64(limit)/float64(h)))), limit
}

// scaleTo resizes src into a new RGBA image. Transparent images are flattened
// onto white because JPEG has no alpha.
func scaleTo(src image.Image, w, h int, k *draw.Kernel) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	op := draw.Src
	if o, ok := src.(interface{ Opaque() bool }); !ok || !o.Opaque() {
		draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
		op = draw.Over
	}
	sb := src.Bounds()
	if sb.Dx() == w && sb.Dy() == h {
		draw.Copy(dst, image.Point{}, src, sb, op, nil)
	} else {
		k.Scale(dst, dst.Bounds(), src, sb, op, nil)
	}
	return dst
}

// applyOrientation turns raw sensor pixels upright according to the EXIF Orientation tag.
func applyOrientation(img *image.RGBA, o int) *image.RGBA {
	if o <= 1 || o > 8 {
		return img
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch o {
			case 2: // mirror horizontal
				dx, dy = w-1-x, y
			case 3: // rotate 180
				dx, dy = w-1-x, h-1-y
			case 4: // mirror vertical
				dx, dy = x, h-1-y
			case 5: // transpose
				dx, dy = y, x
			case 6: // rotate 90 clockwise
				dx, dy = h-1-y, x
			case 7: // transverse
				dx, dy = h-1-y, w-1-x
			case 8: // rotate 90 counter-clockwise
				dx, dy = y, w-1-x
			}
			si := y*img.Stride + x*4
			di := dy*dst.Stride + dx*4
			copy(dst.Pix[di:di+4], img.Pix[si:si+4])
		}
	}
	return dst
}

func writeJPEG(dst string, img image.Image, quality int) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "tmp-*")
	if err != nil {
		return err
	}
	err = jpeg.Encode(tmp, img, &jpeg.Options{Quality: quality})
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
