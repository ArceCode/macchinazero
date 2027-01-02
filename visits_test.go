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
	want := map[string]int64{"views": 6, "visits": 3, "page:/": 2, "page:/item/" + num(it.ID): 2,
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
	v.add(86400, "/", "example.org", true)
	failed := v.take()
	v.add(86400, "/", "", false)
	v.restore(failed)
	if got := v.take()[1]; got["views"] != 2 || got["visits"] != 1 || got["from:example.org"] != 1 {
		t.Fatal("lost counts", got)
	}
	for i := range int64(visitHosts + 10) {
		v.add(86400, "/", "h"+num(i)+".test", true)
	}
	// example.org still holds one of the places for that day.
	if got := v.take()[1]; len(got) != visitHosts-1+3 || got["visits"] != visitHosts+10 {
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
