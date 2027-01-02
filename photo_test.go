package main

import (
	"bytes"
	"image"
	"image/jpeg"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func testPhoto(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	must(t, jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h)), nil))
	// An APP1 segment right after the start marker, as cameras write it.
	exif := "\xff\xe1\x00\x14Exif\x00\x00GPS-secret-1"
	return append([]byte("\xff\xd8"+exif), buf.Bytes()[2:]...)
}

func photoFixture(t *testing.T) (*request, func(int, string, url.Values, ...[]byte) string) {
	t.Helper()
	s := testStore(t)
	key := founder(t, s, "writer")
	founder(t, s, "editor")
	q := authorRequest(t, s, "writer", time.Now().Unix())
	var err error
	q.photos, err = openPhotoDir(t.TempDir() + "/photos")
	must(t, err)
	must(t, q.login("writer", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	return q, func(status int, path string, f url.Values, photos ...[]byte) string {
		t.Helper()
		var buf bytes.Buffer
		form := multipart.NewWriter(&buf)
		must(t, form.WriteField("csrf", q.CSRF))
		for k, values := range f {
			for _, v := range values {
				must(t, form.WriteField(k, v))
			}
		}
		for _, b := range photos {
			field := "photo"
			if bytes.HasPrefix(b, []byte("<")) {
				field = "track"
			}
			w, err := form.CreateFormFile(field, "IMG_private_name.jpg")
			must(t, err)
			_, err = w.Write(b)
			must(t, err)
		}
		must(t, form.Close())
		r := httptest.NewRequest("POST", q.origin+path, &buf)
		r.Header.Set("Content-Type", form.FormDataContentType())
		r.Header.Set("Origin", q.origin)
		r.Header.Set("X-Fragment", "photos")
		r.AddCookie(cookie)
		rec := httptest.NewRecorder()
		q.ServeHTTP(rec, r)
		if rec.Code != status {
			t.Fatalf("%s: got %d, want %d: %.200s", path, rec.Code, status, rec.Body.String())
		}
		return rec.Header().Get("Location") + rec.Body.String()
	}
}

func photoFiles(t *testing.T, q *request) int {
	t.Helper()
	files, err := os.ReadDir(string(q.photos))
	must(t, err)
	return len(files)
}

func TestTripPhotos(t *testing.T) {
	q, post := photoFixture(t)
	now := time.Now().Unix()
	wide, tall := testPhoto(t, 1600, 1200), testPhoto(t, 300, 600)

	// Refusals cost nothing and publish nothing.
	post(400, "/resoconto", tripValues(), testPhoto(t, 1601, 10))
	post(400, "/resoconto", tripValues(), []byte("not a photo"))
	post(400, "/resoconto", tripValues(), wide[:200])
	post(400, "/resoconto", tripValues(), tall, tall, tall, tall, tall)
	post(400, "/resoconto", tripValues(), make([]byte, photoUploadLimit))
	broken := tripValues()
	broken.Set("days", "")
	post(400, "/resoconto", broken, wide)
	balance(t, q.store, "writer", 4096)
	if n := photoFiles(t, q); n != 0 {
		t.Fatalf("%d files after refusals", n)
	}

	path := post(201, "/resoconto", tripValues(), wide, tall)
	balance(t, q.store, "writer", 4092)
	var id int64
	for i := int64(1); i < 20 && id == 0; i++ {
		if it, err := q.get(i, ""); err == nil && it.Trip {
			id = i
		}
	}
	it, err := q.get(id, "")
	must(t, err)
	if len(it.Photos) != 2 || it.Photos[0].Width != 1600 || it.Photos[1].Height != 600 || photoFiles(t, q) != 4 {
		t.Fatal(it.Photos)
	}
	// A linked photo survives the cleanup of abandoned uploads.
	must(t, q.dropPhotos(now+2*photoPending))
	html := getPage(t, q.app, path, 200, nil).Body.String()
	for _, p := range it.Photos {
		if !strings.Contains(html, `href="`+p.URL()+`"`) || !strings.Contains(html, `src="`+p.Thumb()+`"`) {
			t.Fatal("photo missing from the report")
		}
		for link, side := range map[string]int{p.URL(): max(p.Width, p.Height), p.Thumb(): min(640, max(p.Width, p.Height))} {
			w := getPage(t, q.app, link, 200, nil)
			if bytes.Contains(w.Body.Bytes(), []byte("GPS-secret")) || w.Header().Get("Content-Type") != "image/jpeg" ||
				w.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
				t.Fatal("metadata or headers", w.Header())
			}
			cfg, err := jpeg.DecodeConfig(w.Body)
			must(t, err)
			if max(cfg.Width, cfg.Height) != side {
				t.Fatal(link, cfg, side)
			}
		}
	}
	for _, bad := range []string{"/photo/", "/photo/../photo.go", "/photo/%2e%2e/x.jpg", "/photo/" + strings.Repeat("a", 32) + ".jpg"} {
		getPage(t, q.app, bad, 404, nil)
	}

	// Remove one and add another. The version guards against a stale form.
	edit := url.Values{"id": {num(id)}, "version": {"0"}, "remove": {it.Photos[0].Name}}
	post(400, "/photos", edit, tall, tall, tall, tall)
	post(204, "/photos", edit, wide)
	post(400, "/photos", edit)
	must(t, q.dropPhotos(now))
	changed, err := q.get(id, "")
	must(t, err)
	if len(changed.Photos) != 2 || changed.Photos[0].Name != it.Photos[1].Name || changed.Version != 1 || photoFiles(t, q) != 4 {
		t.Fatal(changed.Photos)
	}
	getPage(t, q.app, it.Photos[0].URL(), 404, nil)
	html = getPage(t, q.app, path, 200, nil).Body.String()
	if strings.Contains(html, it.Photos[0].Name) || !strings.Contains(html, changed.Photos[1].Name) {
		t.Fatal("stale guest page")
	}

	// Nobody else can change them, and a name can't be linked twice.
	for _, args := range [][]any{
		{now, "editor", id, 1, ""},
		{now, "writer", id, 1, changed.Photos.String() + "," + it.Photos[0].Name + ":10:10"},
		{it.Time + tripWindow, "writer", id, 1, ""},
	} {
		_, err = q.run(changePhotos, args...)
		refused(t, err)
	}
	_, err = q.insert(&item{content: content{Title: "News"}, Photos: changed.Photos}, "editor", "", "", now)
	refused(t, err)

	_, err = q.run(moderate, "remove", now, "editor", id, "rome palermo")
	must(t, err)
	must(t, q.dropPhotos(now))
	if n := photoFiles(t, q); n != 0 {
		t.Fatalf("%d files left after moderation", n)
	}
}

func TestPhotosFollowTheirAuthor(t *testing.T) {
	q, post := photoFixture(t)
	now := time.Now().Unix()
	post(201, "/resoconto", tripValues(), testPhoto(t, 30, 20))
	it, err := q.get(1, "")
	must(t, err)
	if len(it.Photos) != 1 {
		t.Fatal(it.Photos)
	}
	_, err = q.run(moderate, "anonymize", it.Time+deleteWindow, "writer", 1, "", 0, anonymousAuthor(), "marker")
	must(t, err)
	must(t, q.dropPhotos(now))
	it, err = q.get(1, "")
	must(t, err)
	if it.Status != "live" || !it.Anonymous() || len(it.Photos) != 0 || photoFiles(t, q) != 0 {
		t.Fatal("photos kept after removing the name", it.Photos)
	}
}

func TestAbandonedPhotos(t *testing.T) {
	q, post := photoFixture(t)
	now := time.Now().Unix()
	_, err := q.do("SET", q.prefix+"cool:story:writer", 1)
	must(t, err)
	_, err = q.do("HDEL", q.prefix+"u:writer", "founder")
	must(t, err)
	small := testPhoto(t, 30, 20)
	post(429, "/resoconto", tripValues(), small)
	balance(t, q.store, "writer", 4096)
	must(t, q.dropPhotos(now))
	if photoFiles(t, q) != 2 {
		t.Fatal("deleted an upload in progress")
	}
	must(t, q.dropPhotos(now+photoPending+60))
	if photoFiles(t, q) != 0 {
		t.Fatal("abandoned upload left behind")
	}
	for _, day := range []int64{now / 86400, now/86400 + 1} { // The test can cross midnight.
		_, err = q.do("SET", q.prefix+"photo-limit:writer:"+num(day), photoDailyLimit)
		must(t, err)
	}
	post(429, "/resoconto", tripValues(), small)
	// Without a directory the form still publishes text, and uploads stop.
	q.app.photos = ""
	post(415, "/resoconto", tripValues(), small)
}
