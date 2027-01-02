package main

import (
	"bytes"
	"encoding/xml"
	"io"
	"math"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// A trip report can carry one GPX track. The uploaded file is never stored.
// The server writes a new one with positions and elevations only, and without
// the surroundings of every start and arrival, which may be someone's home.
// The files share the directory and the deletion queue of the photos.
const (
	trackUploadLimit = 2 << 20
	trackReadPoints  = 25000
	trackSavedPoints = 8000
	trackMaxParts    = 100
	trackShortest    = 500.0 // Meters left after the cuts.
	// The hidden circle has its center near the real place, not on it. Several
	// tracks that stop at its edge would otherwise point at the address.
	zoneRadius = 600.0
	zoneShift  = 200.0
	earth      = 6371008.8
)

const trackRefusal = "Could not read the track. Use a GPX file with a recorded or planned route."

var trackPath = regexp.MustCompile(`^/track/([0-9a-f]{32}(?:\.gpx|\.svg|-p\.svg))$`)

// Lengths are whole meters. Without elevations the last four are missing.
type track struct {
	Name                      string
	Meters                    int
	Climbs                    bool
	Up, Down, Lowest, Highest int
}

func (t *track) URL() string     { return "/track/" + t.Name + ".gpx" }
func (t *track) Shape() string   { return "/track/" + t.Name + ".svg" }
func (t *track) Profile() string { return "/track/" + t.Name + "-p.svg" }

// Stored on the story as name:meters or name:meters:up:down:lowest:highest.
func (t *track) String() string {
	if t == nil {
		return ""
	}
	s := t.Name + ":" + strconv.Itoa(t.Meters)
	if t.Climbs {
		for _, n := range []int{t.Up, t.Down, t.Lowest, t.Highest} {
			s += ":" + strconv.Itoa(n)
		}
	}
	return s
}

func parseTrack(raw string) *track {
	f := strings.Split(raw, ":")
	if len(f) != 2 && len(f) != 6 {
		return nil
	}
	n := make([]int, 6)
	for i := 1; i < len(f); i++ {
		n[i], _ = strconv.Atoi(f[i]) // Places below sea level are negative.
	}
	return &track{f[0], n[1], len(f) == 6, n[2], n[3], n[4], n[5]}
}

func (l locale) grouped(n int) string {
	s, sign := strconv.Itoa(n), ""
	if n < 0 {
		s, sign = s[1:], "-"
	}
	sep := ","
	if l == italian {
		sep = "."
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + sep + s[i:]
	}
	return sign + s
}

// One decimal is meaningful only on shorter routes.
func (l locale) kilometers(meters int) string {
	if meters >= 99950 {
		return l.grouped((meters + 500) / 1000)
	}
	s := strconv.FormatFloat(float64(meters)/1000, 'f', 1, 64)
	if l == italian {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

type trackPoint struct {
	lat, lon, ele float64 // The elevation is NaN when unknown.
}

func (p trackPoint) to(o trackPoint) float64 {
	rad := math.Pi / 180
	a, b := math.Sin((o.lat-p.lat)*rad/2), math.Sin((o.lon-p.lon)*rad/2)
	h := a*a + math.Cos(p.lat*rad)*math.Cos(o.lat*rad)*b*b
	return 2 * earth * math.Asin(math.Min(1, math.Sqrt(h)))
}

// A line is continuous. A part is one recording and can have several lines.
type trackLine []trackPoint
type trackPart []trackLine

// Read positions and elevations and skip everything else: names, waypoints,
// times, heart rate. Planned routes count only without a recorded track.
func readGPX(src io.Reader) ([]trackPart, error) {
	refused := bad(trackRefusal)
	d := xml.NewDecoder(src)
	var tracks, routes []trackPart
	var point *trackPoint
	var ele []byte
	inEle, root, total := false, false, 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, refused
		}
		switch v := tok.(type) {
		case xml.StartElement:
			name := v.Name.Local
			if !root {
				if name != "gpx" {
					return nil, refused
				}
				root = true
				continue
			}
			switch name {
			case "trk":
				tracks = append(tracks, nil)
			case "rte":
				routes = append(routes, trackPart{nil})
			case "trkseg":
				if len(tracks) == 0 {
					return nil, refused
				}
				last := &tracks[len(tracks)-1]
				*last = append(*last, nil)
			case "trkpt", "rtept":
				p := trackPoint{math.NaN(), math.NaN(), math.NaN()}
				for _, a := range v.Attr {
					n, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64)
					if err != nil {
						continue
					}
					switch a.Name.Local {
					case "lat":
						p.lat = n
					case "lon":
						p.lon = n
					}
				}
				// Written so that NaN fails too.
				if !(math.Abs(p.lat) <= 90 && math.Abs(p.lon) <= 180) {
					return nil, refused
				}
				if total++; total > trackReadPoints {
					return nil, bad("The track has too many points. Export a simpler one.")
				}
				point = &p
			case "ele":
				inEle, ele = point != nil, nil
			}
			if len(tracks)+len(routes) > trackMaxParts {
				return nil, bad("The track has too many parts.")
			}
		case xml.CharData:
			if inEle && len(ele) < 32 {
				ele = append(ele, v...)
			}
		case xml.EndElement:
			switch v.Name.Local {
			case "ele":
				if inEle {
					n, err := strconv.ParseFloat(strings.TrimSpace(string(ele)), 64)
					if err == nil && n > -500 && n < 9000 {
						point.ele = n
					}
				}
				inEle = false
			case "trkpt", "rtept":
				list := tracks
				if v.Name.Local == "rtept" {
					list = routes
				}
				if point == nil || len(list) == 0 || len(list[len(list)-1]) == 0 {
					return nil, refused
				}
				part := list[len(list)-1]
				line := &part[len(part)-1]
				*line = append(*line, *point)
				point = nil
			}
		}
	}
	for _, list := range [][]trackPart{tracks, routes} {
		for _, part := range list {
			for _, line := range part {
				if len(line) > 1 {
					return list, nil
				}
			}
		}
	}
	return nil, refused
}

// Remove every point near a start or an arrival, including when the route
// passes there again later. A line that crosses the area becomes two.
func hideEnds(parts []trackPart) []trackLine {
	var zones []trackPoint
	hide := func(p trackPoint) {
		angle, shift := rand.Float64()*2*math.Pi, zoneShift*math.Sqrt(rand.Float64())
		degrees := shift / earth * 180 / math.Pi
		p.lat += degrees * math.Sin(angle)
		p.lon += degrees * math.Cos(angle) / math.Max(.01, math.Cos(p.lat*math.Pi/180))
		zones = append(zones, p)
	}
	for _, part := range parts {
		var first, last *trackPoint
		for _, line := range part {
			if len(line) > 0 {
				if first == nil {
					first = &line[0]
				}
				last = &line[len(line)-1]
			}
		}
		if first != nil {
			hide(*first)
			hide(*last)
		}
	}
	hidden := func(p trackPoint) bool {
		for _, z := range zones {
			// A degree of latitude is about 111 km. Skip most of the trigonometry.
			if math.Abs(z.lat-p.lat) < .01 && z.to(p) < zoneRadius {
				return true
			}
		}
		return false
	}
	var out []trackLine
	for _, part := range parts {
		for _, line := range part {
			start := 0
			for i := 0; i <= len(line); i++ {
				if i < len(line) && !hidden(line[i]) {
					continue
				}
				if i-start > 1 {
					out = append(out, line[start:i])
				}
				start = i + 1
			}
		}
	}
	return out
}

// Use elevations only if nearly all points have one, and fill the rest.
func fillElevations(lines []trackLine) bool {
	known, total, flat, first := 0, 0, true, math.NaN()
	for _, line := range lines {
		for _, p := range line {
			total++
			if !math.IsNaN(p.ele) {
				if known++; known == 1 {
					first = p.ele
				}
				flat = flat && p.ele == first
			}
		}
	}
	// Devices without a sensor often write the same number everywhere.
	usable := known*20 >= total*19 && !flat
	last := first
	for _, line := range lines {
		for i := range line {
			if !usable {
				line[i].ele = math.NaN()
			} else if math.IsNaN(line[i].ele) {
				line[i].ele = last
			} else {
				last = line[i].ele
			}
		}
	}
	return usable
}

type trackSample struct{ at, ele float64 }

// Average the elevations over 100 meters and count a climb or a descent only
// once it exceeds 5 meters. Raw GPS noise would add up to imaginary mountains.
func measure(lines []trackLine) (*track, []trackSample) {
	t := &track{Climbs: fillElevations(lines)}
	var samples []trackSample
	var total, up, down float64
	low, high := math.Inf(1), math.Inf(-1)
	for _, line := range lines {
		at := make([]float64, len(line))
		for i := range line {
			if i > 0 {
				total += line[i-1].to(line[i])
			}
			at[i] = total
		}
		if !t.Climbs {
			continue
		}
		from, to, sum, ref := 0, 0, 0.0, 0.0
		for i := range line {
			for to < len(line) && at[to] <= at[i]+50 {
				sum += line[to].ele
				to++
			}
			for at[from] < at[i]-50 {
				sum -= line[from].ele
				from++
			}
			ele := sum / float64(to-from)
			if i == 0 {
				ref = ele
			}
			if d := ele - ref; d >= 5 {
				up, ref = up+d, ele
			} else if d <= -5 {
				down, ref = down-d, ele
			}
			low, high = math.Min(low, ele), math.Max(high, ele)
			samples = append(samples, trackSample{at[i], ele})
		}
	}
	t.Meters = int(math.Round(total))
	if t.Climbs {
		t.Up, t.Down = int(math.Round(up)), int(math.Round(down))
		t.Lowest, t.Highest = int(math.Round(low)), int(math.Round(high))
	}
	return t, samples
}

// Douglas-Peucker on blocks of bounded size, so no input is quadratic.
func (line trackLine) simplify(meters float64) trackLine {
	const block = 1000
	scale := math.Cos(line[0].lat * math.Pi / 180)
	limit := meters / earth * 180 / math.Pi
	keep := make([]bool, len(line))
	var split func(a, b int)
	split = func(a, b int) {
		keep[a], keep[b] = true, true
		x, y := line[a].lon*scale, line[a].lat
		dx, dy := line[b].lon*scale-x, line[b].lat-y
		length, far, worst := dx*dx+dy*dy, 0, limit
		for i := a + 1; i < b; i++ {
			px, py := line[i].lon*scale-x, line[i].lat-y
			if length > 0 {
				s := math.Max(0, math.Min(1, (px*dx+py*dy)/length))
				px, py = px-s*dx, py-s*dy
			}
			if d := math.Hypot(px, py); d > worst {
				far, worst = i, d
			}
		}
		if far > 0 {
			split(a, far)
			split(far, b)
		}
	}
	for a := 0; a < len(line)-1; a += block {
		split(a, min(a+block, len(line)-1))
	}
	var out trackLine
	for i, p := range line {
		if keep[i] {
			out = append(out, p)
		}
	}
	return out
}

func simplified(lines []trackLine, meters float64, limit int) []trackLine {
	for ; meters < 1e6; meters *= 2 {
		out, n := make([]trackLine, len(lines)), 0
		for i, line := range lines {
			out[i] = line.simplify(meters)
			n += len(out[i])
		}
		if n <= limit {
			return out
		}
	}
	return nil // Thousands of separate fragments.
}

func decimals(v float64, n int) string { return strconv.FormatFloat(v, 'f', n, 64) }

func writeGPX(lines []trackLine) []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header + `<gpx version="1.1" creator="` + siteName + `" xmlns="http://www.topografix.com/GPX/1/1"><trk>`)
	for _, line := range lines {
		b.WriteString("<trkseg>\n")
		for _, p := range line {
			b.WriteString(`<trkpt lat="` + decimals(p.lat, 5) + `" lon="` + decimals(p.lon, 5) + `">`)
			if !math.IsNaN(p.ele) {
				b.WriteString("<ele>" + decimals(p.ele, 1) + "</ele>")
			}
			b.WriteString("</trkpt>\n")
		}
		b.WriteString("</trkseg>")
	}
	b.WriteString("</trk></gpx>\n")
	return b.Bytes()
}

// Both drawings are images, so they can't follow the theme of the page.
// This green is readable on the light and on the dark background.
const trackGreen = "#3a9457"

// Show the shape of the route before anyone contacts a map service.
func drawShape(lines []trackLine) []byte {
	const w, h, pad = 640.0, 320.0, 16.0
	south, north, west, east := 90.0, -90.0, 180.0, -180.0
	for _, line := range lines {
		for _, p := range line {
			south, north = math.Min(south, p.lat), math.Max(north, p.lat)
			west, east = math.Min(west, p.lon), math.Max(east, p.lon)
		}
	}
	squeeze := math.Max(.01, math.Cos((south+north)/2*math.Pi/180))
	width, height := (east-west)*squeeze, north-south
	scale := math.Min((w-2*pad)/math.Max(width, 1e-6), (h-2*pad)/math.Max(height, 1e-6))
	place := func(p trackPoint) string {
		x := w/2 + ((p.lon-west)*squeeze-width/2)*scale
		y := h/2 - ((p.lat-south)-height/2)*scale
		return decimals(x, 1) + " " + decimals(y, 1)
	}
	var b bytes.Buffer
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 640 320"><path fill="none" stroke="` + trackGreen +
		`" stroke-width="3" stroke-linejoin="round" stroke-linecap="round" d="`)
	// Half a pixel of this drawing, in meters.
	detail := .5 / scale * math.Pi / 180 * earth
	for _, line := range lines {
		for i, p := range line.simplify(detail) {
			if i == 0 {
				b.WriteByte('M')
			} else {
				b.WriteByte('L')
			}
			b.WriteString(place(p))
		}
	}
	b.WriteString(`"/></svg>`)
	return b.Bytes()
}

func drawProfile(samples []trackSample) []byte {
	const bins = 320
	total := math.Max(samples[len(samples)-1].at, 1)
	var sum [bins]float64
	var count [bins]int
	for _, s := range samples {
		i := min(bins-1, int(s.at/total*bins))
		sum[i], count[i] = sum[i]+s.ele, count[i]+1
	}
	low, high := math.Inf(1), math.Inf(-1)
	for i := range sum {
		if count[i] > 0 {
			sum[i] /= float64(count[i])
			low, high = math.Min(low, sum[i]), math.Max(high, sum[i])
		}
	}
	// A flat route must not look like the Alps.
	span := math.Max(high-low, 100)
	line, first, last := "", "", ""
	for i := range sum {
		if count[i] > 0 {
			x := decimals((float64(i)+.5)*2, 0)
			if line == "" {
				first = x
			} else {
				line += "L"
			}
			line += x + " " + decimals(92-84*(sum[i]-low)/span, 1)
			last = x
		}
	}
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 640 96"><path fill="` + trackGreen +
		`" fill-opacity=".25" d="M` + line + "L" + last + " 96L" + first + ` 96Z"/><path fill="none" stroke="` + trackGreen +
		`" stroke-width="2" stroke-linejoin="round" d="M` + line + `"/></svg>`)
}

type trackFiles struct {
	*track
	gpx, shape, profile []byte
}

func cleanTrack(src io.Reader) (*trackFiles, error) {
	parts, err := readGPX(src)
	if err != nil {
		return nil, err
	}
	lines := hideEnds(parts)
	t, samples := measure(lines)
	if float64(t.Meters) < trackShortest {
		return nil, bad("The track is too short. We cut about 600 meters around the start and the arrival.")
	}
	saved := simplified(lines, 2, trackSavedPoints)
	if saved == nil {
		return nil, bad(trackRefusal)
	}
	out := &trackFiles{track: t, gpx: writeGPX(saved), shape: drawShape(saved)}
	if t.Climbs {
		out.profile = drawProfile(samples)
	}
	return out, nil
}

func (q *request) trackFile() *multipart.FileHeader {
	if q.r.MultipartForm == nil || len(q.r.MultipartForm.File["track"]) == 0 {
		return nil
	}
	return q.r.MultipartForm.File["track"][0]
}

func (q *request) saveTrack(file *multipart.FileHeader) (*track, error) {
	if file == nil {
		return nil, nil
	}
	if !q.PhotosEnabled() {
		return nil, missing()
	}
	if file.Size > trackUploadLimit {
		return nil, bad("The track has too many points. Export a simpler one.")
	}
	if err := q.countUploads(1); err != nil {
		return nil, err
	}
	src, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	t, err := cleanTrack(src)
	if err != nil {
		return nil, err
	}
	if t.Name, err = q.reserveUpload(); err != nil {
		return nil, err
	}
	for suffix, data := range map[string][]byte{".gpx": t.gpx, ".svg": t.shape, "-p.svg": t.profile} {
		if data != nil {
			if err = q.photos.put(t.Name+suffix, data); err != nil {
				return nil, err
			}
		}
	}
	return t.track, nil
}

func (a *app) serveTrack(w http.ResponseWriter, r *http.Request) {
	m := trackPath.FindStringSubmatch(r.URL.Path)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	media := "image/svg+xml"
	if strings.HasSuffix(m[1], ".gpx") {
		media = "application/gpx+xml"
		w.Header().Set("Content-Disposition", "attachment")
	}
	a.serveUpload(w, r, m[1], media)
}
