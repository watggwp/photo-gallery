package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

// jpegWithExif builds a JPEG whose left half is red and right half blue,
// carrying an EXIF Orientation tag and DateTimeOriginal.
func jpegWithExif(t *testing.T, w, h, orient int, taken string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{220, 20, 20, 255}
			if x >= w/2 {
				c = color.RGBA{20, 20, 220, 255}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	if orient == 0 {
		return buf.Bytes()
	}

	le := binary.LittleEndian
	tiff := make([]byte, 76)
	copy(tiff, "II*\x00")
	le.PutUint32(tiff[4:], 8)
	// IFD0 @8: Orientation, ExifIFD pointer
	le.PutUint16(tiff[8:], 2)
	e := tiff[10:]
	le.PutUint16(e[0:], 0x0112)
	le.PutUint16(e[2:], 3)
	le.PutUint32(e[4:], 1)
	le.PutUint16(e[8:], uint16(orient))
	e = tiff[22:]
	le.PutUint16(e[0:], 0x8769)
	le.PutUint16(e[2:], 4)
	le.PutUint32(e[4:], 1)
	le.PutUint32(e[8:], 38)
	// Exif IFD @38: DateTimeOriginal -> string @56
	le.PutUint16(tiff[38:], 1)
	e = tiff[40:]
	le.PutUint16(e[0:], 0x9003)
	le.PutUint16(e[2:], 2)
	le.PutUint32(e[4:], 20)
	le.PutUint32(e[8:], 56)
	copy(tiff[56:], taken+"\x00")

	app1 := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(app1)+2))
	seg = append(seg, app1...)
	jp := buf.Bytes()
	return append(append(append([]byte{}, jp[:2]...), seg...), jp[2:]...)
}

func writeFile(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLibrary(t *testing.T) {
	root := t.TempDir()
	data := t.TempDir()
	wedding := filepath.Join(root, "งานแต่ง A")
	writeFile(t, filepath.Join(wedding, "rotated.jpg"), jpegWithExif(t, 400, 200, 6, "2026:11:12 10:30:00"))
	writeFile(t, filepath.Join(wedding, "day2.jpg"), jpegWithExif(t, 300, 200, 1, "2026:11:13 09:00:00"))
	for i := range 40 {
		writeFile(t, filepath.Join(wedding, "พิธีเช้า", "p"+string(rune('a'+i%26))+string(rune('a'+i/26))+".jpg"), jpegWithExif(t, 60, 40, 0, ""))
	}
	writeFile(t, filepath.Join(root, "งานบวช B", "note.txt"), []byte("not a photo"))
	writeFile(t, filepath.Join(root, "งานบวช B", "broken.jpg"), []byte("not really a jpeg"))

	lib := NewLibrary(root, data)
	t.Cleanup(lib.thumbs.wg.Wait) // let background thumbnailing finish before temp dirs are removed
	if err := lib.Scan(); err != nil {
		t.Fatal(err)
	}

	home, ok := lib.Folder("")
	if !ok || len(home.Subfolders) != 2 || home.Count != 0 {
		t.Fatalf("home = %+v", home)
	}

	f, ok := lib.Folder("งานแต่ง A")
	if !ok || f.Count != 2 || len(f.Subfolders) != 1 || f.Subfolders[0].Count != 40 {
		t.Fatalf("wedding = %+v", f)
	}
	if f.Total != 42 || f.First != "2026-11-12" || f.Last < f.First {
		t.Fatalf("wedding totals = %d %s..%s", f.Total, f.First, f.Last)
	}
	if deep, _, _ := lib.Feed("งานแต่ง A", true, 1, 0, 100); len(deep) != 42 {
		t.Fatalf("deep feed = %d photos", len(deep))
	}
	if own, _, _ := lib.Feed("งานแต่ง A", false, 1, 0, 100); len(own) != 2 {
		t.Fatalf("own feed = %d photos", len(own))
	}
	if len(f.Crumbs) != 2 || f.Crumbs[1].Name != "งานแต่ง A" {
		t.Fatalf("crumbs = %+v", f.Crumbs)
	}

	// Subfolders are separate: the wedding feed only has its own 2 photos.
	tl, _ := lib.Timeline("งานแต่ง A")
	if len(tl.Days) != 2 || tl.Days[0].Day != "2026-11-12" || tl.Days[1].Day != "2026-11-13" {
		t.Fatalf("timeline days = %+v", tl.Days)
	}
	rot := tl.Days[0].Photos[0]
	if rot.W != 200 || rot.H != 400 {
		t.Fatalf("rotated photo should be portrait 200x400, got %dx%d", rot.W, rot.H)
	}

	// Feed: same seed pages through every photo exactly once.
	seen := map[string]bool{}
	for page := 0; ; page++ {
		ph, done, ok := lib.Feed("งานแต่ง A/พิธีเช้า", false, 42, page, 15)
		if !ok {
			t.Fatal("feed not found")
		}
		for _, p := range ph {
			if seen[p.K] {
				t.Fatalf("photo %s repeated", p.K)
			}
			seen[p.K] = true
		}
		if done {
			break
		}
	}
	if len(seen) != 40 {
		t.Fatalf("feed covered %d of 40", len(seen))
	}
	a, _, _ := lib.Feed("งานแต่ง A/พิธีเช้า", false, 1, 0, 40)
	b, _, _ := lib.Feed("งานแต่ง A/พิธีเช้า", false, 2, 0, 40)
	same := true
	for i := range a {
		same = same && a[i].K == b[i].K
	}
	if same {
		t.Fatal("different seeds gave the same order")
	}

	// Thumbnails: rotated correctly (red on top after rotating 90° clockwise).
	p := lib.Lookup(rot.K)
	if err := lib.thumbs.Ensure(p, lib.Abs(p)); err != nil {
		t.Fatal(err)
	}
	fh, err := os.Open(lib.thumbs.Path(p.Key, "t"))
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	th, err := jpeg.Decode(fh)
	if err != nil {
		t.Fatal(err)
	}
	if b := th.Bounds(); b.Dx() != 200 || b.Dy() != 400 {
		t.Fatalf("thumb size %v", b)
	}
	top := color.RGBAModel.Convert(th.At(100, 50)).(color.RGBA)
	bottom := color.RGBAModel.Convert(th.At(100, 350)).(color.RGBA)
	if top.R < 150 || bottom.B < 150 {
		t.Fatalf("orientation wrong: top=%v bottom=%v", top, bottom)
	}

	// Cover-wall size: small, same orientation; caches from before it existed
	// get it derived from the thumbnail.
	checkWall := func() {
		t.Helper()
		f, err := os.Open(lib.thumbs.Path(p.Key, "w"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		cfg, err := jpeg.DecodeConfig(f)
		if err != nil || cfg.Width != 200 || cfg.Height != 400 { // 200x400 already fits in 480
			t.Fatalf("wall image %dx%d %v", cfg.Width, cfg.Height, err)
		}
	}
	checkWall()
	if err := os.Remove(lib.thumbs.Path(p.Key, "w")); err != nil {
		t.Fatal(err)
	}
	if err := lib.thumbs.Ensure(p, lib.Abs(p)); err != nil {
		t.Fatal(err)
	}
	checkWall()
	if w, h := fit(2400, 1600, wallMax); w != 480 || h != 320 {
		t.Fatalf("fit = %dx%d", w, h)
	}

	// A rescan uses the cache and a fresh library loads it from disk.
	lib2 := NewLibrary(root, data)
	if len(lib2.cache) != 43 { // 42 photos + the broken one
		t.Fatalf("cache entries = %d", len(lib2.cache))
	}
}

func TestValidName(t *testing.T) {
	for _, bad := range []string{"", ".", "..", ".hidden", "a/b", "a:b", "ab.", "ab "} {
		if validName(bad) == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	for _, good := range []string{"งานแต่ง คุณเอ & คุณบี", "2026-11 ทริป", "a.b"} {
		if err := validName(good); err != nil {
			t.Errorf("%q rejected: %v", good, err)
		}
	}
}

func TestHEIC(t *testing.T) {
	src, err := os.ReadFile("testdata/iphone.heic")
	if err != nil {
		t.Fatal(err)
	}
	root, data := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(root, "ทริป", "IMG_0001.HEIC"), src)

	lib := NewLibrary(root, data)
	t.Cleanup(lib.thumbs.wg.Wait)
	if err := lib.Scan(); err != nil {
		t.Fatal(err)
	}
	tl, ok := lib.Timeline("ทริป")
	if !ok || len(tl.Days) != 1 || len(tl.Days[0].Photos) != 1 {
		t.Fatalf("HEIC not indexed: %+v", tl)
	}
	pj := tl.Days[0].Photos[0]
	if pj.W != 1346 || pj.H != 1346 {
		t.Fatalf("HEIC size %dx%d", pj.W, pj.H)
	}
	p := lib.Lookup(pj.K)
	if p.Orient != 1 {
		t.Fatalf("HEIC must not be rotated twice, orient=%d", p.Orient)
	}
	if err := lib.thumbs.Ensure(p, lib.Abs(p)); err != nil {
		t.Fatal(err)
	}
	for _, size := range []string{"t", "l"} {
		f, err := os.Open(lib.thumbs.Path(p.Key, size))
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(f)
		f.Close()
		if err != nil || img.Bounds().Dx() == 0 {
			t.Fatalf("bad %s jpeg: %v", size, err)
		}
	}
}
