package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gomodule/redigo/redis"
)

const testBrowser = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/140.0 Safari/537.36"

func TestVisits(t *testing.T) {
	s, now, key := moderatorFixture(t)
	q := authorRequest(t, s, "operator", now)
	a := q.app
	it := &item{content: content{Title: "A night train to <Vienna>", URL: "https://example.com/train"}}
	_, err := s.insert(it, "alice", "", "", now)
	must(t, err)
	get := func(path string, headers map[string]string, cookie *http.Cookie) {
		t.Helper()
		r := httptest.NewRequest("GET", a.origin+path, nil)
		r.Header.Set("User-Agent", testBrowser)
		r.Header.Set("Accept-Language", "it")
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		a.ServeHTTP(httptest.NewRecorder(), r)
	}
	from := func(u string) map[string]string { return map[string]string{"Referer": u} }
	story := it.Permalink()
	get("/", nil, nil)
	get("/", from("https://www.Example.org/secret?q=1"), nil) // From the guest cache.
	get(story, from(a.origin+"/"), nil)
	get(story, from("https://example.org/"), nil)
	get("/search?q=private", from(a.origin+"/"), nil)
	get("/u/alice", from(a.origin+"/"), nil)
	// None of these is a reader opening a public page.
	get("/", map[string]string{"User-Agent": "Mozilla/5.0 (compatible; Googlebot/2.1)"}, nil)
	get("/", map[string]string{"User-Agent": "curl/8"}, nil)
	get("/", map[string]string{"Accept-Language": ""}, nil)
	get("/", map[string]string{"Cache-Control": "max-age=0"}, nil)
	get("/", map[string]string{"Sec-Purpose": "prefetch"}, nil)
	get("/rss", nil, nil)
	get("/pulse", nil, nil)
	get("/item/999999", nil, nil)
	get("/s/missing", nil, nil)
	must(t, a.saveVisits())
	must(t, a.saveVisits()) // Nothing is added twice.

	counts, err := redis.Int64Map(s.do("HGETALL", s.visitKey(a.started.Unix()/86400)))
	must(t, err)
	want := map[string]int64{"views": 6, "visits": 3, "computer": 3, "page:/": 2, "page:/item/" + num(it.ID): 2,
		"page:/search": 1, "page:/u/": 1, "from:example.org": 2}
	if len(counts) != len(want) {
		t.Fatal("unexpected counters", counts)
	}
	for field, n := range want {
		if counts[field] != n {
			t.Errorf("%s: got %d want %d", field, counts[field], n)
		}
	}
	if ttl, err := redis.Int64(s.do("TTL", s.visitKey(a.started.Unix()/86400))); err != nil || ttl < visitLifetime-2*86400 {
		t.Fatal("counters do not expire", ttl, err)
	}

	member := authorRequest(t, s, "alice", now)
	must(t, member.login("alice", key))
	cookie := member.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	getPage(t, a, "/statistiche", 404, nil)
	getPage(t, a, "/statistiche", 404, cookie)

	adminKey := founder(t, s, "second")
	admin := authorRequest(t, s, "second", now)
	must(t, admin.login("second", adminKey))
	cookie = admin.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	get("/", nil, cookie)
	html := getPage(t, a, "/statistiche?days=7", 200, cookie).Body.String()
	for _, text := range []string{"<dt>Visits</dt><dd>3</dd>", "<dt>Page views</dt><dd>6</dd>", `content="noindex"`,
		"A night train to &lt;Vienna&gt;", "example.org</th><td>2</td>", "Direct or unknown</th><td>1</td>", "User profiles"} {
		if !strings.Contains(html, text) {
			t.Errorf("statistics missing %q", text)
		}
	}
	if strings.Contains(html, "style=") || strings.Contains(html, "private") || strings.Contains(html, "secret") {
		t.Error("unexpected detail in the statistics")
	}
}

func TestVisitsRestore(t *testing.T) {
	var v visitLog
	v.add(86400, "views", "visits")
	v.addSource(86400, "example.org")
	failed := v.take()
	v.add(86400, "views")
	v.restore(failed)
	if got := v.take()[1]; got["views"] != 2 || got["visits"] != 1 || got["from:example.org"] != 1 {
		t.Fatal("lost counts", got)
	}
	for i := range int64(visitHosts + 10) {
		v.addSource(86400, "h"+num(i)+".test")
	}
	// example.org still holds one of the places for that day.
	if got := v.take()[1]; len(got) != visitHosts-1 {
		t.Fatal("unbounded referring sites", len(got))
	}
}

func TestChartScale(t *testing.T) {
	for top, want := range map[int64]int64{0: 2, 2: 2, 3: 4, 5: 10, 11: 20, 101: 200, 4001: 10000} {
		if got := chartScale(top); got != want {
			t.Errorf("%d: %d", top, got)
		}
	}
}

func TestVisitDetails(t *testing.T) {
	s, now, key := moderatorFixture(t)
	adminKey := founder(t, s, "second")
	a, err := newApp(s, "https://example.test")
	must(t, err)
	it := &item{content: content{Title: "Charging in the Alps", URL: "https://www.source.example/a"}, topics: topics{Theme: "elettrico"}}
	_, err = s.insert(it, "alice", "", "", now)
	must(t, err)
	text := &item{content: content{Title: "No link here", Text: "Only text."}}
	_, err = s.insert(text, "bruno", "", "", now)
	must(t, err)
	login := func(name, key string) *http.Cookie {
		q := authorRequest(t, s, name, now)
		must(t, q.login(name, key))
		return q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	}
	send := func(method, path, body, agent, origin string, cookie *http.Cookie) int {
		t.Helper()
		r := httptest.NewRequest(method, a.origin+path, strings.NewReader(body))
		r.Header.Set("User-Agent", agent)
		r.Header.Set("Accept-Language", "it")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
		r.Header.Set("Origin", origin)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w.Code
	}
	phone := "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 Chrome/140.0 Mobile Safari/537.36"
	admin, click := login("second", adminKey), "id="+num(it.ID)
	send("GET", it.Permalink(), "", phone, "", nil)
	send("GET", "/tema/elettrico", "", testBrowser, "", nil)
	for _, tc := range []struct {
		body, agent, origin string
		cookie              *http.Cookie
		code                int
	}{
		{click, phone, a.origin, nil, 204},
		{click, testBrowser, a.origin, login("alice", key), 204},
		{click, testBrowser, a.origin, admin, 204},
		{click, "curl/8", a.origin, nil, 204},
		{click, testBrowser, "https://elsewhere.test", nil, 403},
		{"id=" + num(text.ID), testBrowser, a.origin, nil, 204},
		{"id=999999", testBrowser, a.origin, nil, 204},
		{"id=x", testBrowser, a.origin, nil, 204},
	} {
		if got := send("POST", "/clic", tc.body, tc.agent, tc.origin, tc.cookie); got != tc.code {
			t.Errorf("%s: got %d want %d", tc.body, got, tc.code)
		}
	}
	member := authorRequest(t, s, "alice", now)
	member.app = a
	member.countPost(&item{ID: 9, Root: 1})
	member.countPost(&item{ID: 9, Root: 9, topics: topics{Trip: true}})
	member.countPost(&item{ID: 9, Root: 9})
	boss := authorRequest(t, s, "second", now)
	boss.app = a
	boss.countPost(&item{ID: 9, Root: 1})

	must(t, a.saveVisits())
	r, err := s.visitReport(now, 7)
	must(t, err)
	today := r.Days[6]
	if r.Clicks != 2 || r.Phone != "50%" || today.Comments != 1 || today.Trips != 1 || today.Joins != 0 {
		t.Fatal("unexpected totals", r.Clicks, r.Phone, today)
	}
	if got := r.Themes[0]; got.Theme != "elettrico" || got.Views != 2 || got.Clicks != 2 || len(r.Themes) != len(themes) {
		t.Fatal("unexpected themes", r.Themes)
	}
	if len(r.Publishers) != 1 || r.Publishers[0] != (visitCount{Label: "source.example", Count: 2}) {
		t.Fatal("unexpected sources", r.Publishers)
	}
	html := getPage(t, a, "/statistiche", 200, admin).Body.String()
	for _, want := range []string{"Charging in the Alps", "source.example", "50%", "Trip reports <b>1</b>"} {
		if !strings.Contains(html, want) {
			t.Errorf("statistics missing %q", want)
		}
	}
}
