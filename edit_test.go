package main

import (
	"bytes"
	"encoding/json"
	"image/jpeg"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newEditServer(t *testing.T) (*Library, *Shares, func(method, path string, body any) (int, []byte)) {
	t.Helper()
	root, data := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(root, "งาน A", "wide.jpg"), jpegWithExif(t, 400, 200, 1, "2026:11:12 10:00:00"))
	writeFile(t, filepath.Join(root, "งาน A", "two.jpg"), jpegWithExif(t, 300, 200, 1, "2026:11:13 10:00:00"))
	writeFile(t, filepath.Join(root, "งาน A", "sub", "s.jpg"), jpegWithExif(t, 50, 40, 0, ""))
	writeFile(t, filepath.Join(root, "งาน B", "b.jpg"), jpegWithExif(t, 50, 40, 0, ""))
	lib := NewLibrary(root, data)
	t.Cleanup(lib.thumbs.wg.Wait)
	if err := lib.Scan(); err != nil {
		t.Fatal(err)
	}
	shares := LoadShares(filepath.Join(data, "shares.json"))
	srv := NewServer(lib, shares, os.DirFS("."), nil)
	do := func(method, path string, body any) (int, []byte) {
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes()
	}
	return lib, shares, do
}

func TestEditing(t *testing.T) {
	lib, shares, do := newEditServer(t)
	admin := "/api/admin/" + shares.Admin() + "/"
	post := func(action string, body any) []byte {
		t.Helper()
		code, out := do("POST", admin+action, body)
		if code != 200 {
			t.Fatalf("%s: %d %s", action, code, out)
		}
		return out
	}
	tokA := shares.Token("งาน A")
	guest := func(path string) (int, string) {
		code, out := do("GET", "/api/s/"+tokA+path, nil)
		return code, string(out)
	}

	// title, caption and cover show up for guests
	post("event/update", map[string]any{"path": "งาน A", "title": "งานแต่ง เอ & บี", "desc": "ขอบคุณทุกคน", "cover": "two.jpg"})
	if _, out := guest(""); !strings.Contains(out, "งานแต่ง เอ \\u0026 บี") || !strings.Contains(out, "ขอบคุณทุกคน") {
		t.Fatalf("guest info = %s", out)
	}
	idx := lib.Index()
	two := lib.PhotosIn("งาน A", []string{"two.jpg"})["two.jpg"]
	if idx[0].Title != "งานแต่ง เอ & บี" || idx[0].Cover != two.Key {
		t.Fatalf("index = %+v", idx[0])
	}

	// rotate: size swaps, key changes, thumbnail is portrait
	before := lib.PhotosIn("งาน A", []string{"wide.jpg"})["wide.jpg"]
	post("photos/rotate", map[string]any{"path": "งาน A", "names": []string{"wide.jpg"}, "deg": 90})
	after := lib.PhotosIn("งาน A", []string{"wide.jpg"})["wide.jpg"]
	if after.W != 200 || after.H != 400 || after.Key == before.Key || after.Rot != 90 {
		t.Fatalf("rotated photo = %+v", after)
	}
	if err := lib.thumbs.Ensure(after, lib.Abs(after)); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(lib.thumbs.Path(after.Key, "t"))
	cfg, _ := jpeg.DecodeConfig(f)
	f.Close()
	if cfg.Width != 200 || cfg.Height != 400 {
		t.Fatalf("rotated thumbnail %dx%d", cfg.Width, cfg.Height)
	}

	// hide: guests lose it (feed, timeline, image), owner still sees it
	post("photos/hide", map[string]any{"path": "งาน A", "names": []string{"two.jpg"}, "hidden": true})
	if _, out := guest("/timeline"); strings.Contains(out, "two.jpg") {
		t.Fatal("hidden photo still in guest timeline")
	}
	two = lib.PhotosIn("งาน A", []string{"two.jpg"})["two.jpg"]
	if code, _ := do("GET", "/img/"+tokA+"/"+two.Key+"/t", nil); code != 404 {
		t.Fatalf("guest got hidden image: %d", code)
	}
	if code, _ := do("GET", "/img/"+shares.Admin()+"/"+two.Key+"/t", nil); code != 200 {
		t.Fatalf("owner can't see hidden image: %d", code)
	}
	if ed, _ := lib.Edit("งาน A"); len(ed.Photos) != 2 {
		t.Fatalf("editor should list hidden photos too: %d", len(ed.Photos))
	}
	if idx := lib.Index(); idx[0].Count != 1 || idx[0].Hidden != 1 {
		t.Fatalf("counts = %d visible, %d hidden", idx[0].Count, idx[0].Hidden)
	}
	post("photos/hide", map[string]any{"path": "งาน A", "names": []string{"two.jpg"}, "hidden": false})

	// dates: set, shift, reset
	set := time.Date(2025, 1, 2, 15, 0, 0, 0, time.Local).Unix()
	post("photos/date", map[string]any{"path": "งาน A", "names": []string{"wide.jpg"}, "taken": set})
	if p := lib.PhotosIn("งาน A", []string{"wide.jpg"})["wide.jpg"]; p.Day != "2025-01-02" {
		t.Fatalf("set date: %s", p.Day)
	}
	post("photos/date", map[string]any{"path": "งาน A", "names": []string{"wide.jpg"}, "shift": 24 * 3600})
	if p := lib.PhotosIn("งาน A", []string{"wide.jpg"})["wide.jpg"]; p.Day != "2025-01-03" {
		t.Fatalf("shift date: %s", p.Day)
	}
	post("photos/date", map[string]any{"path": "งาน A", "names": []string{"wide.jpg"}, "reset": true})
	if p := lib.PhotosIn("งาน A", []string{"wide.jpg"})["wide.jpg"]; p.Day != "2026-11-12" {
		t.Fatalf("reset date: %s", p.Day)
	}

	// rename the event: link, title, rotation and thumbnails follow
	wide := lib.PhotosIn("งาน A", []string{"wide.jpg"})["wide.jpg"]
	var ren struct{ Path string }
	json.Unmarshal(post("event/rename", map[string]any{"path": "งาน A", "name": "งานใหม่"}), &ren)
	if ren.Path != "งานใหม่" {
		t.Fatalf("rename -> %q", ren.Path)
	}
	if code, out := guest(""); code != 200 || !strings.Contains(out, "งานแต่ง เอ") {
		t.Fatalf("link broke after rename: %d %s", code, out)
	}
	if p, _ := shares.Path(shares.Token("งานใหม่/sub")); p != "งานใหม่/sub" {
		t.Fatal("subfolder link not carried over")
	}
	moved := lib.PhotosIn("งานใหม่", []string{"wide.jpg"})["wide.jpg"]
	if moved == nil || moved.Rot != 90 {
		t.Fatalf("rotation lost on rename: %+v", moved)
	}
	if _, err := os.Stat(lib.thumbs.Path(moved.Key, "t")); err != nil {
		t.Fatal("thumbnail not carried over on rename")
	}
	if wide.Key == moved.Key {
		t.Fatal("key should change with the path")
	}

	// move a photo to another event
	post("photos/move", map[string]any{"path": "งานใหม่", "names": []string{"wide.jpg"}, "to": "งาน B"})
	inB := lib.PhotosIn("งาน B", []string{"wide.jpg"})["wide.jpg"]
	if inB == nil || inB.Rot != 90 {
		t.Fatalf("moved photo: %+v", inB)
	}
	if _, err := os.Stat(lib.thumbs.Path(inB.Key, "t")); err != nil {
		t.Fatal("thumbnail not carried over on move")
	}

	// delete photos -> trash -> restore
	post("photos/delete", map[string]any{"path": "งาน B", "names": []string{"wide.jpg", "b.jpg"}})
	if ed, _ := lib.Edit("งาน B"); len(ed.Photos) != 0 {
		t.Fatal("photos not deleted")
	}
	_, out := do("GET", admin+"trash", nil)
	var trash []trashInfo
	json.Unmarshal(out, &trash)
	if len(trash) != 1 || trash[0].Files != 2 || trash[0].Kind != "photos" {
		t.Fatalf("trash = %+v", trash)
	}
	post("trash/restore", map[string]any{"id": trash[0].ID})
	if back := lib.PhotosIn("งาน B", []string{"wide.jpg", "b.jpg"}); len(back) != 2 || back["wide.jpg"].Rot != 90 {
		t.Fatalf("restore: %+v", back)
	}

	// delete the event: link dies; restore brings it back with a new link
	post("event/delete", map[string]any{"path": "งานใหม่"})
	if code, _ := guest(""); code != 404 {
		t.Fatalf("deleted event's link still works: %d", code)
	}
	_, out = do("GET", admin+"trash", nil)
	json.Unmarshal(out, &trash)
	if len(trash) != 1 || trash[0].Kind != "event" || trash[0].Title != "งานแต่ง เอ & บี" {
		t.Fatalf("trash = %+v", trash)
	}
	post("trash/restore", map[string]any{"id": trash[0].ID})
	if ed, ok := lib.Edit("งานใหม่"); !ok || ed.Title != "งานแต่ง เอ & บี" {
		t.Fatalf("event not restored with its title: %+v", ed)
	}

	// purge empties the trash for good
	post("photos/delete", map[string]any{"path": "งาน B", "names": []string{"b.jpg"}})
	post("trash/purge", map[string]any{"id": ""})
	_, out = do("GET", admin+"trash", nil)
	if strings.TrimSpace(string(out)) != "[]" {
		t.Fatalf("trash not empty: %s", out)
	}
	if lib.meta.Photo("งาน B/b.jpg") != (PhotoMeta{}) {
		t.Fatal("edits of purged photo kept")
	}

	// delete, then rename the event, then restore: the photo goes to the
	// renamed event instead of bringing the old folder back
	post("photos/delete", map[string]any{"path": "งานใหม่", "names": []string{"two.jpg"}})
	post("event/rename", map[string]any{"path": "งานใหม่", "name": "ชื่อล่าสุด"})
	_, out = do("GET", admin+"trash", nil)
	json.Unmarshal(out, &trash)
	if len(trash) != 1 || trash[0].Path != "ชื่อล่าสุด" {
		t.Fatalf("trash not retargeted: %+v", trash)
	}
	post("trash/restore", map[string]any{"id": trash[0].ID})
	if len(lib.PhotosIn("ชื่อล่าสุด", []string{"two.jpg"})) != 1 {
		t.Fatal("photo not restored into the renamed event")
	}
	if _, err := os.Stat(filepath.Join(lib.root, "งานใหม่")); err == nil {
		t.Fatal("restore recreated the old folder")
	}

	// bad input
	for _, c := range []struct {
		action string
		body   any
	}{
		{"photos/rotate", map[string]any{"path": "งาน B", "names": []string{"nope.jpg"}, "deg": 90}},
		{"photos/move", map[string]any{"path": "งาน B", "names": []string{"wide.jpg"}, "to": "../x"}},
		{"event/rename", map[string]any{"path": "งาน B", "name": "a/b"}},
		{"event/rename", map[string]any{"path": "งาน B", "name": "ชื่อล่าสุด"}}, // taken
		{"event/delete", map[string]any{"path": ""}},                            // root
		{"trash/restore", map[string]any{"id": "../../etc"}},
	} {
		if code, _ := do("POST", admin+c.action, c.body); code != 400 {
			t.Errorf("%s %v: got %d, want 400", c.action, c.body, code)
		}
	}
	// guests can't edit
	if code, _ := do("POST", "/api/admin/"+url.PathEscape(tokA)+"/event/delete", map[string]any{"path": "งาน B"}); code != 404 {
		t.Fatalf("share token could edit: %d", code)
	}
}
