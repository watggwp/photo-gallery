package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShareLinks(t *testing.T) {
	root, data := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(root, "งาน A", "a.jpg"), jpegWithExif(t, 40, 30, 0, ""))
	writeFile(t, filepath.Join(root, "งาน B", "b.jpg"), jpegWithExif(t, 40, 30, 0, ""))
	lib := NewLibrary(root, data)
	t.Cleanup(lib.thumbs.wg.Wait)
	if err := lib.Scan(); err != nil {
		t.Fatal(err)
	}
	shares := LoadShares(filepath.Join(data, "shares.json"))
	srv := NewServer(lib, shares, os.DirFS("."), nil)

	get := func(path string, fromLoopback bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if fromLoopback {
			req.RemoteAddr = "127.0.0.1:5555"
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	post := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest("POST", path, nil))
		return rec
	}
	admin := shares.Admin()

	// owner list hands out tokens
	if rec := get("/api/admin/wrong-key/folders", false); rec.Code != 404 {
		t.Fatalf("wrong admin key gave %d", rec.Code)
	}
	rec := get("/api/admin/"+admin+"/folders", false)
	var list struct{ Events []adminEntry }
	json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Events) != 2 {
		t.Fatalf("events = %+v", list.Events)
	}
	tokA, tokB := list.Events[0].Token, list.Events[1].Token
	if tokA == "" || tokA == tokB || strings.Contains(tokA, "งาน") {
		t.Fatalf("bad tokens %q %q", tokA, tokB)
	}

	// guest view by token, no folder paths leaked
	rec = get("/api/s/"+tokA, false)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"path"`) {
		t.Fatalf("event info: %d %s", rec.Code, rec.Body)
	}
	if get("/api/s/not-a-token", false).Code != 404 {
		t.Fatal("unknown token should 404")
	}

	// images: own event yes, other event no
	keyA := list.Events[0].Cover
	keyB := list.Events[1].Cover
	if c := get("/img/"+tokA+"/"+keyA+"/t", false).Code; c != 200 {
		t.Fatalf("own image = %d", c)
	}
	if c := get("/img/"+tokA+"/"+keyB+"/t", false).Code; c != 404 {
		t.Fatalf("other event's image through A's token = %d", c)
	}
	if c := get("/img/"+admin+"/"+keyB+"/t", false).Code; c != 200 {
		t.Fatalf("admin image = %d", c)
	}

	// rotating kills the old link and its images
	rec = post("/api/admin/" + admin + "/rotate?path=" + url.QueryEscape("งาน A"))
	var rot struct{ Token string }
	json.Unmarshal(rec.Body.Bytes(), &rot)
	if rec.Code != 200 || rot.Token == "" || rot.Token == tokA {
		t.Fatalf("rotate: %d %s", rec.Code, rec.Body)
	}
	if get("/api/s/"+tokA, false).Code != 404 || get("/img/"+tokA+"/"+keyA+"/t", false).Code != 404 {
		t.Fatal("old link still works after rotate")
	}
	if get("/api/s/"+rot.Token+"/timeline", false).Code != 200 {
		t.Fatal("new link doesn't work")
	}
	// B untouched
	if get("/api/s/"+tokB, false).Code != 200 {
		t.Fatal("rotating A broke B")
	}

	// tokens survive a restart
	if again := LoadShares(filepath.Join(data, "shares.json")); again.Admin() != admin {
		t.Fatal("admin key not persisted")
	} else if p, ok := again.Path(rot.Token); !ok || p != "งาน A" {
		t.Fatal("rotated token not persisted")
	}

	// "/" only opens the owner page on the server machine itself
	if rec := get("/", true); rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), admin) {
		t.Fatalf("loopback / = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := get("/", false); rec.Code != 200 || strings.Contains(rec.Body.String(), admin) {
		t.Fatalf("remote / leaked admin page: %d", rec.Code)
	}
	// old readable URLs are gone
	if rec := get("/api/folders", false); rec.Code != 404 {
		t.Fatalf("/api/folders = %d", rec.Code)
	}
}
