package main

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/gomodule/redigo/redis"
)

// Trip reports can carry a few photos. Redis holds only their names and
// sizes. The files live in a directory, never in memory or in the database.
const (
	maxPhotos        = 4
	photoUploadLimit = maxPhotos<<20 + trackUploadLimit + 128<<10 // Entire multipart body, including the answers.
	photoDailyLimit  = 40                                         // Tracks count too.
	photoPending     = 3600                                       // Seconds before an unpublished upload is deleted.
)

var tripPicture = pictureLimits{side: 1600, thumb: 640, full: 450 << 10, small: 90 << 10, quality: 82,
	refusal: "Could not read a photo. Use JPEG photos up to 1600 pixels per side."}

var (
	changePhotos = script("photos", "front")
	photoPath    = regexp.MustCompile(`^/photo/([0-9a-f]{32}(?:-s)?\.jpg)$`)
)

type photo struct {
	Name             string
	Width, Height, N int
}

func (p photo) URL() string   { return "/photo/" + p.Name + ".jpg" }
func (p photo) Thumb() string { return "/photo/" + p.Name + "-s.jpg" }

// Stored on the story as name:width:height, separated by commas.
type photoList []photo

func (l photoList) String() string {
	var out []string
	for _, p := range l {
		out = append(out, p.Name+":"+strconv.Itoa(p.Width)+":"+strconv.Itoa(p.Height))
	}
	return strings.Join(out, ",")
}

func parsePhotos(raw string) photoList {
	var l photoList
	for _, entry := range strings.Split(raw, ",") {
		if f := strings.Split(entry, ":"); len(f) == 3 {
			l = append(l, photo{f[0], int(number(f[1])), int(number(f[2])), len(l) + 1})
		}
	}
	return l
}

// The only code that touches the files. Names are flat and never reused, so
// the directory can be copied to an S3-compatible bucket as it is. Replace
// these three methods to keep the photos there.
type photoDir string

func openPhotoDir(path string) (photoDir, error) {
	if path == "" {
		return "", nil
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", err
	}
	// Discover a read-only directory now, not at the first report.
	f, err := os.CreateTemp(path, ".check-*")
	if err != nil {
		return "", err
	}
	f.Close()
	return photoDir(path), os.Remove(f.Name())
}

func (d photoDir) put(name string, data []byte) error {
	return os.WriteFile(filepath.Join(string(d), name), data, 0o600)
}

func (d photoDir) open(name string) (io.ReadSeekCloser, error) {
	return os.Open(filepath.Join(string(d), name))
}

func (d photoDir) remove(name string) error {
	err := os.Remove(filepath.Join(string(d), name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (a *app) PhotosEnabled() bool { return a.photos != "" }
func (a *app) MaxPhotos() int      { return maxPhotos }

func photoForm(path string) bool { return path == "/resoconto" || path == "/photos" }

func multipartForm(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
}

// Names are random and never listed, and a removed photo loses its file.
// No session or Redis lookup is needed, so any proxy or CDN can cache these.
func (a *app) servePhoto(w http.ResponseWriter, r *http.Request) {
	m := photoPath.FindStringSubmatch(r.URL.Path)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	a.serveUpload(w, r, m[1], "image/jpeg")
}

func (a *app) serveUpload(w http.ResponseWriter, r *http.Request, name, media string) {
	if !a.PhotosEnabled() {
		http.NotFound(w, r)
		return
	}
	f, err := a.photos.open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", media)
	h.Set("Cache-Control", "public, max-age=86400")
	h.Set("Cross-Origin-Resource-Policy", "same-origin") // Other sites can't use our bandwidth.
	h.Set("ETag", `"`+name+`"`)
	http.ServeContent(w, r, name, a.started, f)
}

func (q *request) photoFiles() []*multipart.FileHeader {
	if q.r.MultipartForm == nil {
		return nil
	}
	return q.r.MultipartForm.File["photo"]
}

func (q *request) countUploads(files int) error {
	key := q.prefix + "photo-limit:" + q.viewer() + ":" + num(q.Now/86400)
	n, err := redis.Int(q.do("INCRBY", key, files))
	if err != nil {
		return err
	}
	if _, err = q.do("EXPIRE", key, 86400); err != nil {
		return err
	}
	if n > photoDailyLimit {
		return &problem{http.StatusTooManyRequests, "Daily limit of photos and tracks reached. Try again tomorrow."}
	}
	return nil
}

// Schedule each deletion before writing the file. Publication cancels it in
// the same transaction that links the photo, so no failure leaves an orphan.
func (q *request) reserveUpload() (string, error) {
	name := digest(token())[:32]
	_, err := q.do("ZADD", q.prefix+"photos:drop", q.Now+photoPending, name)
	return name, err
}

func (q *request) savePhotos(files []*multipart.FileHeader) (photoList, error) {
	if len(files) == 0 {
		return nil, nil
	}
	if !q.PhotosEnabled() {
		return nil, missing()
	}
	if len(files) > maxPhotos {
		return nil, bad("Use up to 4 photos.")
	}
	if err := q.countUploads(len(files)); err != nil {
		return nil, err
	}
	var saved photoList
	for _, file := range files {
		pic, err := readPicture(file, tripPicture)
		if err != nil {
			return nil, err
		}
		name, err := q.reserveUpload()
		if err != nil {
			return nil, err
		}
		if err = q.photos.put(name+".jpg", pic.full); err != nil {
			return nil, err
		}
		if err = q.photos.put(name+"-s.jpg", pic.thumb); err != nil {
			return nil, err
		}
		saved = append(saved, photo{Name: name, Width: pic.width, Height: pic.height})
	}
	return saved, nil
}

// Forget a name only after its files are gone, so a crash repeats the work.
func (a *app) dropPhotos(now int64) error {
	if !a.PhotosEnabled() {
		return nil
	}
	key := a.prefix + "photos:drop"
	names, err := redis.Strings(a.do("ZRANGEBYSCORE", key, "-inf", now, "LIMIT", 0, 32))
	if err != nil {
		return err
	}
	for _, name := range names {
		for _, suffix := range []string{".jpg", "-s.jpg", ".gpx", ".svg", "-p.svg"} {
			if err := a.photos.remove(name + suffix); err != nil {
				return err
			}
		}
		if _, err := a.do("ZREM", key, name); err != nil {
			return err
		}
	}
	return nil
}

func (r row) CanChangePhotos() bool {
	return r.PhotosEnabled() && r.Item.Trip && r.Item.Story() && r.CanEdit()
}

func (q *request) ownReport(rawID string) (*item, error) {
	id, err := parseID(rawID)
	if err != nil {
		return nil, err
	}
	it, err := q.get(id, "")
	if err != nil {
		return nil, err
	}
	if !(row{&page{request: q}, it}).CanChangePhotos() {
		return nil, missing()
	}
	return it, nil
}

func (p *page) photosPage(rawID string) error {
	it, err := p.ownReport(rawID)
	if err != nil {
		return err
	}
	p.View, p.Title, p.Target = "photos", p.lang.text("title.photos"), it
	return nil
}

// Keep the current photos in order, without the ones marked for removal,
// followed by the new ones. A new track replaces the current one.
func (q *request) updatePhotos(f url.Values) error {
	it, err := q.ownReport(f.Get("id"))
	if err != nil {
		return err
	}
	if f.Get("version") != num(it.Version) {
		return bad("This item changed. Reload before continuing.")
	}
	var photos photoList
	for _, p := range it.Photos {
		if !listed(f["remove"], p.Name) {
			photos = append(photos, p)
		}
	}
	files := q.photoFiles()
	if len(photos)+len(files) > maxPhotos {
		return bad("Use up to 4 photos.")
	}
	route, file := it.Track, q.trackFile()
	if route != nil && listed(f["remove"], route.Name) {
		route = nil
	}
	if len(files) > 0 || len(photos) != len(it.Photos) || file != nil || route != it.Track {
		if file != nil {
			if route, err = q.saveTrack(file); err != nil {
				return err
			}
		}
		added, err := q.savePhotos(files)
		if err != nil {
			return err
		}
		if _, err = q.run(changePhotos, q.Now, q.viewer(), it.ID, it.Version, append(photos, added...).String(), route.String()); err != nil {
			return err
		}
	}
	return q.postSaved(it, http.StatusNoContent)
}
