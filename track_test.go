package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"net/url"
	"strings"
	"testing"
	"time"
)

var testHome = trackPoint{41.9, 12.5, 0}

// A ride that goes east from home, climbs 100 meters, returns past the front
// door and ends in the south. Points are about 83 meters apart.
func testGPX() []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><gpx xmlns="http://www.topografix.com/GPX/1/1"><metadata><name>Secret name</name><time>2026-05-01T08:00:00Z</time></metadata>` +
		`<wpt lat="41.9" lon="12.5"><ele>1</ele><name>Secret home</name></wpt><trk><name>Secret ride</name><trkseg>`)
	point := func(lat, lon, ele float64) {
		fmt.Fprintf(&b, `<trkpt lat="%f" lon="%f"><ele>%f</ele><time>2026-05-01T08:00:00Z</time><extensions><hr>171</hr></extensions></trkpt>`, lat, lon, ele)
	}
	for i := range 101 {
		point(41.9, 12.5+float64(i)*.001, 50+float64(i))
	}
	for i := range 101 {
		point(41.9, 12.6-float64(i)*.001, 150-float64(i))
	}
	for i := range 101 {
		point(41.9-float64(i)*.001, 12.5, 50)
	}
	b.WriteString(`</trkseg></trk></gpx>`)
	return []byte(b.String())
}

func TestCleanTrack(t *testing.T) {
	arrival := trackPoint{41.8, 12.5, 0}
	for range 20 { // The hidden circles are random.
		c, err := cleanTrack(bytes.NewReader(testGPX()))
		must(t, err)
		for _, secret := range []string{"ecret", "2026", "171", "wpt", "time"} {
			if bytes.Contains(c.gpx, []byte(secret)) {
				t.Fatal("kept", secret)
			}
		}
		parts, err := readGPX(bytes.NewReader(c.gpx))
		must(t, err)
		if len(parts[0]) != 2 {
			t.Fatalf("%d lines, want a gap at home", len(parts[0]))
		}
		for _, line := range parts[0] {
			for _, p := range line {
				if p.to(testHome) < 399 || p.to(arrival) < 399 {
					t.Fatalf("a point is %.0f meters from a hidden place", min(p.to(testHome), p.to(arrival)))
				}
			}
		}
		// 27.7 km in all, minus about 600 meters on four sides.
		if c.Meters < 24000 || c.Meters > 26500 || !c.Climbs || c.Up < 80 || c.Up > 100 || c.Down < 80 || c.Down > 100 ||
			c.Lowest < 49 || c.Highest > 151 || c.Highest < 145 {
			t.Fatalf("%+v", *c.track)
		}
		for _, svg := range [][]byte{c.shape, c.profile} {
			must(t, xml.Unmarshal(svg, new(struct{})))
			if bytes.Contains(svg, []byte("NaN")) || bytes.Contains(svg, []byte("Inf")) {
				t.Fatal(string(svg))
			}
		}
		if back := parseTrack(c.String()); *back != *c.track {
			t.Fatal(back, c.track)
		}
	}
}

func TestTrackInput(t *testing.T) {
	planned := `<gpx><rte><rtept lat="45" lon="9"/><rtept lat="45.1" lon="9"/><rtept lat="45.2" lon="9.1"/><rtept lat="45.3" lon="9"/></rte></gpx>`
	c, err := cleanTrack(strings.NewReader(planned))
	must(t, err)
	if c.Climbs || c.profile != nil || c.Meters < 13000 || c.Meters > 14000 || *parseTrack(c.String()) != *c.track {
		t.Fatalf("%+v", *c.track)
	}
	for _, raw := range []string{"", "text", "<html></html>", "<gpx></gpx>", "<gpx><trk><trkseg></trkseg></trk></gpx>",
		"<gpx><trkpt lat='1' lon='1'></trkpt></gpx>", "<gpx><trkseg><trkpt lat='1' lon='1'/></trkseg></gpx>",
		"<gpx><trk><trkseg><trkpt lat='NaN' lon='1'/><trkpt lat='1' lon='1'/></trkseg></trk></gpx>",
		"<gpx><trk><trkseg><trkpt lat='91' lon='1'/><trkpt lat='1' lon='1'/></trkseg></trk></gpx>",
		"<gpx><trk><trkseg><trkpt lat='1' lon='1'/><trkpt lat='1' lon='1.001'/></trkseg></trk></gpx>",
		"<gpx><trk><ele></trk></gpx>", "<gpx><trk></ele></trk></gpx>",
		"<gpx>" + strings.Repeat("<trk></trk>", trackMaxParts+1) + "</gpx>", planned[:60]} {
		_, err := cleanTrack(strings.NewReader(raw))
		refused(t, err)
	}
	// A scribble with the largest number of points stays quick and small.
	line := make(trackLine, trackReadPoints)
	for i := range line {
		line[i] = trackPoint{45 + float64(i%2)*.01 + float64(i)*1e-5, 9, math.NaN()}
	}
	start := time.Now()
	saved := simplified([]trackLine{line}, 2, trackSavedPoints)
	if time.Since(start) > 5*time.Second || len(saved) != 0 && len(saved[0]) > trackSavedPoints {
		t.Fatal(time.Since(start), len(saved))
	}
	if italian.kilometers(12345) != "12,3" || italian.kilometers(1234567) != "1.235" || english.grouped(-1234) != "-1,234" {
		t.Fatal("number format")
	}
}

func TestTripTrack(t *testing.T) {
	q, post := photoFixture(t)
	now := time.Now().Unix()
	post(400, "/resoconto", tripValues(), []byte("<gpx></gpx>"))
	balance(t, q.store, "writer", 4096)
	if n := photoFiles(t, q); n != 0 {
		t.Fatalf("%d files after a refusal", n)
	}
	path := post(201, "/resoconto", tripValues(), testGPX(), testPhoto(t, 30, 20))
	id := int64(1)
	for ; id < 20; id++ {
		if it, err := q.get(id, ""); err == nil && it.Trip {
			break
		}
	}
	it, err := q.get(id, "")
	must(t, err)
	if it.Track == nil || len(it.Photos) != 1 || photoFiles(t, q) != 5 {
		t.Fatal("track not linked", it.Track)
	}
	must(t, q.dropPhotos(now+2*photoPending))
	page := getPage(t, q.app, path, 200, nil)
	html := page.Body.String()
	for _, want := range []string{it.Track.URL(), it.Track.Shape(), it.Track.Profile(), "/static/track.js", "data-show-map"} {
		if !strings.Contains(html, want) {
			t.Fatal("missing", want)
		}
	}
	// Only discussions can show tiles, and never before a click.
	if strings.Contains(html, "tile.openstreetmap") || !strings.Contains(page.Header().Get("Content-Security-Policy"), "https://tile.openstreetmap.org;") ||
		strings.Contains(getPage(t, q.app, "/new", 200, nil).Header().Get("Content-Security-Policy"), "openstreetmap") {
		t.Fatal("map policy")
	}
	file := getPage(t, q.app, it.Track.URL(), 200, nil)
	if file.Header().Get("Content-Type") != "application/gpx+xml" || file.Header().Get("Content-Disposition") != "attachment" {
		t.Fatal(file.Header())
	}
	getPage(t, q.app, it.Track.Shape(), 200, nil)
	getPage(t, q.app, strings.Replace(it.Track.URL(), "/track/", "/photo/", 1), 404, nil)
	getPage(t, q.app, "/track/../photo.go", 404, nil)

	// Replace it and keep the photo, then remove only the track.
	post(204, "/photos", url.Values{"id": {num(id)}, "version": {"0"}}, testGPX())
	must(t, q.dropPhotos(now))
	changed, err := q.get(id, "")
	must(t, err)
	if changed.Track == nil || changed.Track.Name == it.Track.Name || len(changed.Photos) != 1 || photoFiles(t, q) != 5 {
		t.Fatal(changed.Track, photoFiles(t, q))
	}
	getPage(t, q.app, it.Track.URL(), 404, nil)
	_, err = q.run(changePhotos, now, "writer", id, 1, changed.Photos.String(), it.Track.String())
	refused(t, err) // A deleted track can't come back.
	post(204, "/photos", url.Values{"id": {num(id)}, "version": {"1"}, "remove": {changed.Track.Name}})
	must(t, q.dropPhotos(now))
	if it, err = q.get(id, ""); err != nil || it.Track != nil || len(it.Photos) != 1 || photoFiles(t, q) != 2 {
		t.Fatal(err, it.Track, photoFiles(t, q))
	}

	// It follows its author and never belongs to other stories.
	post(204, "/photos", url.Values{"id": {num(id)}, "version": {"2"}}, testGPX())
	it, err = q.get(id, "")
	must(t, err)
	_, err = q.insert(&item{content: content{Title: "News"}, Track: it.Track}, "editor", "", "", now)
	refused(t, err)
	_, err = q.run(moderate, "anonymize", it.Time+deleteWindow, "writer", id, "", it.Version, anonymousAuthor(), "marker")
	must(t, err)
	must(t, q.dropPhotos(now))
	if it, err = q.get(id, ""); err != nil || it.Track != nil || photoFiles(t, q) != 0 {
		t.Fatal(err, it.Track, photoFiles(t, q))
	}
}
