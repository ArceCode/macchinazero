package main

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/gomodule/redigo/redis"
)

const (
	visitLifetime = 400 * 86400 // A little over a year, to compare seasons.
	visitHosts    = 500         // Distinct referring sites per process and day.
	visitRows     = 15
)

// Count page views in memory and add them to one Redis hash per day. The
// counters never see an address, an account, a cookie or a browser name.
//
// A visit is a page view that did not start from a link on this site. This
// needs no identifier, so nobody can be followed from one page to the next.
type visitLog struct {
	sync.Mutex
	pending map[int64]map[string]int64
	day     int64
	hosts   map[string]bool
}

// The hash fields are "views", "visits", "phone", "computer", "joins",
// "comments", "trips", "page:<key>", "from:<host>", "click:<story ID>" and
// "source:<host>".
func (v *visitLog) add(now int64, fields ...string) {
	v.Lock()
	defer v.Unlock()
	counts := v.counts(now / 86400)
	for _, field := range fields {
		counts[field]++
	}
}

func (v *visitLog) counts(day int64) map[string]int64 {
	if v.pending == nil {
		v.pending = make(map[int64]map[string]int64)
	}
	counts := v.pending[day]
	if counts == nil {
		counts = make(map[string]int64)
		v.pending[day] = counts
	}
	return counts
}

func (v *visitLog) addSource(now int64, host string) {
	day := now / 86400
	v.Lock()
	defer v.Unlock()
	if v.day != day || v.hosts == nil {
		v.day, v.hosts = day, make(map[string]bool)
	}
	// Anyone can invent a referring site. Bound what they can store.
	if !v.hosts[host] && len(v.hosts) >= visitHosts {
		return
	}
	v.hosts[host] = true
	v.counts(day)["from:"+host]++
}

func (v *visitLog) take() map[int64]map[string]int64 {
	v.Lock()
	defer v.Unlock()
	out := v.pending
	v.pending = nil
	return out
}

// Put counts back after a failed write, for the next attempt.
func (v *visitLog) restore(days map[int64]map[string]int64) {
	v.Lock()
	defer v.Unlock()
	if v.pending == nil {
		v.pending = days
		return
	}
	for day, counts := range days {
		if v.pending[day] == nil {
			v.pending[day] = counts
			continue
		}
		for field, n := range counts {
			v.pending[day][field] += n
		}
	}
}

func (s *store) visitKey(day int64) string { return s.prefix + "visits:" + num(day) }

func (a *app) saveVisits() error {
	days := a.visits.take()
	if len(days) == 0 {
		return nil
	}
	c := a.primary.Get()
	defer c.Close()
	c.Send("MULTI")
	for day, counts := range days {
		key := a.visitKey(day)
		for field, n := range counts {
			c.Send("HINCRBY", key, field, n)
		}
		c.Send("EXPIREAT", key, day*86400+visitLifetime)
	}
	c.Send("SET", a.prefix+"visits:since", slices.Min(slices.Collect(maps.Keys(days))), "NX")
	if _, err := c.Do("EXEC"); err != nil {
		a.visits.restore(days)
		return err
	}
	return nil
}

// Name the public page being read, or return nothing for private pages and
// forms. Search words and comment links are dropped with the query string.
func visitPage(path string) string {
	switch path {
	case "/", "/new", "/comments", "/communities", "/search", "/about", "/privacy", "/join", "/login":
		return path
	}
	if topic, _ := english.topicPage(path); topic != "" {
		return path
	}
	if id, err := parseStoryPath(path); err == nil {
		return "/item/" + num(id)
	}
	if sub, ok := strings.CutPrefix(path, "/s/"); ok && validCommunity(sub) {
		return path
	}
	if strings.HasPrefix(path, "/u/") {
		return "/u/" // Never say whose profile was read.
	}
	return ""
}

// Crawlers that say so, and programs that don't look like a browser.
func automated(agent, languages string) bool {
	agent = strings.ToLower(agent)
	if languages == "" || !strings.HasPrefix(agent, "mozilla/") {
		return true
	}
	for _, word := range []string{"bot", "crawl", "spider", "slurp", "preview", "headless", "facebookexternalhit", "monitor", "lighthouse"} {
		if strings.Contains(agent, word) {
			return true
		}
	}
	return false
}

// Return the site a reader came from, without the page address, and whether
// the request started outside this site.
func (a *app) arrival(referer string) (string, bool) {
	u, err := url.Parse(referer)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return "", true
	}
	if u.Host == a.host || strings.HasSuffix(u.Host, "."+a.host) {
		return "", false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if len(host) > 100 || !strings.Contains(host, ".") ||
		strings.Trim(host, "abcdefghijklmnopqrstuvwxyz0123456789.-") != "" {
		return "", true
	}
	return host, true
}

// Call this once for each page sent successfully. Home admins manage the site,
// so their own reading would hide how many other people visit.
func (q *request) countVisit() {
	h := q.r.Header
	if q.uncounted || q.r.Method != "GET" || q.User.CanModerate("") || automated(h.Get("User-Agent"), h.Get("Accept-Language")) ||
		strings.Contains(h.Get("Sec-Purpose")+h.Get("Purpose"), "prefetch") {
		return
	}
	// Reloading sends the original referring site again.
	if h.Get("Cache-Control") == "max-age=0" {
		return
	}
	page := visitPage(q.r.URL.Path)
	if page == "" {
		return
	}
	host, arrival := q.arrival(h.Get("Referer"))
	q.visits.add(q.Now, "views", "page:"+page)
	if !arrival {
		return
	}
	q.visits.add(q.Now, "visits", device(h.Get("User-Agent")))
	if host != "" {
		q.visits.addSource(q.Now, host)
	}
}

// Keep one of two words, never the browser or the model.
func device(agent string) string {
	if strings.Contains(agent, "Mobi") || strings.Contains(agent, "Android") {
		return "phone"
	}
	return "computer"
}

// Count what members do, leaving out Home admins as in the visits.
func (q *request) countEvent(field string) {
	if !q.User.CanModerate("") {
		q.visits.add(q.Now, field)
	}
}

func (q *request) countPost(it *item) {
	if !it.Story() {
		q.countEvent("comments")
	} else if it.Trip {
		q.countEvent("trips")
	}
}

// The browser reports that a reader opened the link of a story. Nothing says
// who did, and only published stories have a counter.
func (q *request) countClick(raw string) error {
	q.w.WriteHeader(http.StatusNoContent)
	h := q.r.Header
	id, err := parseID(raw)
	if err != nil || q.User.CanModerate("") || automated(h.Get("User-Agent"), h.Get("Accept-Language")) {
		return nil
	}
	it, err := q.get(id, "")
	if err != nil || !it.Story() || it.Status != "live" {
		return nil
	}
	if host := domain(it.URL); host != "" {
		q.visits.add(q.Now, "clicks", "click:"+num(id), "source:"+host)
	}
	return nil
}

type visitDay struct {
	Time, Visits, Views    int64
	Joins, Comments, Trips int64
}

// Positions are percentages, because the policy forbids inline styles.
type visitBar struct {
	Time, Count                      int64
	X, Width, Slot, SlotX, Y, Height string
}

type visitChart struct {
	Label        string
	Total, Scale int64
	Bars         []visitBar
}

type themeCount struct {
	Theme, Path   string
	Views, Clicks int64
}

type visitCount struct {
	Label, Path string
	Count       int64
}

type visitReport struct {
	Period               int
	Periods              [3]int
	Today, Visits, Views int64
	Clicks, Since        int64
	Phone                string // Share of visits, when known.
	Days                 []visitDay
	Chart                visitChart
	Members              []visitChart
	Pages, Sources       []visitCount
	Opened, Publishers   []visitCount
	Themes               []themeCount
}

func (r *visitReport) First() int64 { return r.Days[0].Time }
func (r *visitReport) Last() int64  { return r.Days[len(r.Days)-1].Time }
func (r *visitReport) Recent() []visitDay {
	days := slices.Clone(r.Days)
	slices.Reverse(days)
	return days
}

// Round the top of the chart to a number that is easy to read.
func chartScale(top int64) int64 {
	for unit := int64(1); ; unit *= 10 {
		for _, step := range []int64{2, 4, 10} {
			if top <= step*unit {
				return step * unit
			}
		}
	}
}

func newChart(label string, days []visitDay, value func(*visitDay) int64) visitChart {
	c := visitChart{Label: label}
	var top int64
	for i := range days {
		n := value(&days[i])
		c.Total += n
		top = max(top, n)
	}
	c.Scale = chartScale(top)
	percent := func(n float64) string { return fmt.Sprintf("%.3f%%", n) }
	slot := 100 / float64(len(days))
	width := min(slot*.78, 4)
	for i := range days {
		n := value(&days[i])
		height := 100 * float64(n) / float64(c.Scale)
		c.Bars = append(c.Bars, visitBar{Time: days[i].Time, Count: n,
			Slot: percent(slot), SlotX: percent(slot * float64(i)),
			Width: percent(width), X: percent(slot*(float64(i)+.5) - width/2),
			// The chart clips the extra height, which squares off the bottom.
			Y: percent(100 - height), Height: percent(height + 10)})
	}
	return c
}

func topCounts(counts map[string]int64) []visitCount {
	out := make([]visitCount, 0, len(counts))
	for name, n := range counts {
		out = append(out, visitCount{Label: name, Count: n})
	}
	slices.SortFunc(out, func(a, b visitCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Label, b.Label))
	})
	return out[:min(len(out), visitRows)]
}

func (s *store) visitReport(now int64, period int) (*visitReport, error) {
	c := s.primary.Get()
	defer c.Close()
	today := now / 86400
	c.Send("GET", s.prefix+"visits:since")
	for i := range period {
		c.Send("HGETALL", s.visitKey(today-int64(period-1-i)))
	}
	replies, err := redis.Values(c.Do(""))
	if err != nil {
		return nil, err
	}
	r := &visitReport{Period: period, Periods: [3]int{7, 30, 90}}
	since, err := redis.Int64(replies[0], nil)
	if err != nil && err != redis.ErrNil {
		return nil, err
	}
	r.Since = since * 86400
	pages, sources := make(map[string]int64), make(map[string]int64)
	clicks, publishers := make(map[string]int64), make(map[string]int64)
	var known, phone, computer int64
	for i, reply := range replies[1:] {
		counts, err := redis.Int64Map(reply, nil)
		if err != nil {
			return nil, err
		}
		day := visitDay{Time: (today - int64(period-1-i)) * 86400, Visits: counts["visits"], Views: counts["views"],
			Joins: counts["joins"], Comments: counts["comments"], Trips: counts["trips"]}
		r.Visits += day.Visits
		r.Views += day.Views
		r.Today = day.Visits
		r.Clicks += counts["clicks"]
		phone += counts["phone"]
		computer += counts["computer"]
		for field, n := range counts {
			if page, ok := strings.CutPrefix(field, "page:"); ok {
				pages[page] += n
			} else if host, ok := strings.CutPrefix(field, "from:"); ok {
				sources[host] += n
				known += n
			} else if id, ok := strings.CutPrefix(field, "click:"); ok {
				clicks["/item/"+id] += n
			} else if host, ok := strings.CutPrefix(field, "source:"); ok {
				publishers[host] += n
			}
		}
		r.Days = append(r.Days, day)
	}
	if phone+computer > 0 {
		r.Phone = fmt.Sprintf("%d%%", (100*phone+(phone+computer)/2)/(phone+computer))
	}
	if r.Themes, err = s.themeCounts(c, pages, clicks); err != nil {
		return nil, err
	}
	r.Opened, r.Publishers = topCounts(clicks), topCounts(publishers)
	r.Pages = topCounts(pages)
	if r.Visits > known {
		sources[""] = r.Visits - known
	}
	r.Sources = topCounts(sources)
	return r, nil
}

// Add up theme pages and stories by their current theme, in the site's order.
func (s *store) themeCounts(c redis.Conn, pages, clicks map[string]int64) ([]themeCount, error) {
	byTheme := make(map[string]*themeCount)
	var out []themeCount
	for _, theme := range themes {
		byTheme[theme] = &themeCount{Theme: theme, Path: "/tema/" + theme, Views: pages["/tema/"+theme]}
	}
	byTheme[""] = &themeCount{}
	stories := make(map[string]bool)
	for _, counts := range []map[string]int64{pages, clicks} {
		for path := range counts {
			if strings.HasPrefix(path, "/item/") {
				stories[path] = true
			}
		}
	}
	for batch := range slices.Chunk(slices.Collect(maps.Keys(stories)), 1000) {
		for _, path := range batch {
			c.Send("HGET", s.prefix+"i:"+strings.TrimPrefix(path, "/item/"), "theme")
		}
		found, err := redis.Strings(c.Do(""))
		if err != nil {
			return nil, err
		}
		for i, path := range batch {
			row := byTheme[found[i]]
			if row == nil {
				row = byTheme[""]
			}
			row.Views += pages[path]
			row.Clicks += clicks[path]
		}
	}
	for _, theme := range append(slices.Clone(themes), "") {
		if row := byTheme[theme]; theme != "" || row.Views+row.Clicks > 0 {
			out = append(out, *row)
		}
	}
	return out, nil
}

func (p *page) visitsPage(period int64) error {
	if !p.User.CanModerate("") {
		return missing()
	}
	if period != 7 && period != 90 {
		period = 30
	}
	// Include what this process has counted in the last second.
	if err := p.saveVisits(); err != nil {
		return err
	}
	r, err := p.visitReport(p.Now, int(period))
	if err != nil {
		return err
	}
	for _, rows := range [][]visitCount{r.Pages, r.Opened} {
		for i := range rows {
			if err := p.labelPage(&rows[i]); err != nil {
				return err
			}
		}
	}
	r.Chart = newChart(p.lang.text("visits.by_day"), r.Days, func(d *visitDay) int64 { return d.Visits })
	r.Members = []visitChart{
		newChart(p.lang.text("visits.joins"), r.Days, func(d *visitDay) int64 { return d.Joins }),
		newChart(p.lang.text("visits.comments"), r.Days, func(d *visitDay) int64 { return d.Comments }),
		newChart(p.lang.text("visits.trips"), r.Days, func(d *visitDay) int64 { return d.Trips }),
	}
	for i := range r.Sources {
		if r.Sources[i].Label == "" {
			r.Sources[i].Label = p.lang.text("visits.direct")
		}
	}
	p.View, p.Title, p.Visits = "visits", p.lang.text("title.visits"), r
	return nil
}

// Keep only story IDs with the counts, and read the titles when showing them.
// A story removed since then loses its title here too.
func (p *page) labelPage(row *visitCount) error {
	path := row.Label
	row.Path = path
	titles := map[string]string{
		"/": "title.top", "/new": "title.new", "/comments": "title.comments", "/communities": "title.communities",
		"/search": "title.search_stories", "/about": "title.about", "/privacy": "title.privacy",
		"/join": "title.create_an_account", "/login": "title.log_in", "/u/": "visits.profiles",
	}
	if key := titles[path]; key != "" {
		row.Label = p.lang.text(key)
		if path == "/u/" {
			row.Path = ""
		}
		return nil
	}
	if _, title := p.lang.topicPage(path); title != "" {
		row.Label = title
		return nil
	}
	if sub, ok := strings.CutPrefix(path, "/s/"); ok {
		row.Label = communityLabel(sub)
		return nil
	}
	id, err := parseStoryPath(path)
	if err != nil {
		return nil
	}
	story, err := p.get(id, "")
	var gone *problem
	if err != nil && !errors.As(err, &gone) {
		return err
	}
	if err != nil || story.Status != "live" || story.Title == "" {
		row.Label, row.Path = p.lang.text("visits.removed"), ""
		return nil
	}
	row.Label, row.Path = story.Title, story.Permalink()
	return nil
}
