package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func autoRun(t *testing.T, s *store, bot, input string) []autoResult {
	t.Helper()
	var out bytes.Buffer
	must(t, s.autoPublish(bot, strings.NewReader(input), &out))
	var results []autoResult
	for dec := json.NewDecoder(&out); dec.More(); {
		var r autoResult
		must(t, dec.Decode(&r))
		results = append(results, r)
	}
	return results
}

func TestAutomaticPosts(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "writer")
	refused(t, s.createBot("Bad Name"))
	refused(t, s.createBot("writer"))
	must(t, s.createBot("notizie"))
	const first = `{"title":"New cycle route","url":"https://example.org/route?utm_source=rss","summary":"A short <b>summary</b>.","theme":"bici","zone":"veneto"}`
	got := autoRun(t, s, "notizie", first+"\n\n"+strings.Join([]string{
		`{"title":"Same link","url":"https://example.org/route","summary":"Again"}`,
		`{"title":"No summary","url":"https://example.org/2"}`,
		`{"title":"No link","summary":"Text"}`,
		`{"title":"Bad theme","url":"https://example.org/3","summary":"Text","theme":"barche"}`,
		`{"title":"Typo","url":"https://example.org/4","sumary":"Text"}`,
		`not json`,
		`{"title":"Second","url":"https://example.org/5","summary":"Text"}`,
	}, "\n"))
	var states []string
	for _, r := range got {
		states = append(states, r.Status)
	}
	if want := "published duplicate invalid invalid invalid invalid invalid published"; strings.Join(states, " ") != want {
		t.Fatalf("got %v, want %s", states, want)
	}
	it, err := s.get(got[0].ID, "")
	must(t, err)
	if it.Author != "notizie" || !it.Bot || it.Mod || it.Theme != "bici" || it.Zone != "veneto" || it.Trip || got[0].Path != it.Permalink() {
		t.Fatalf("unexpected story %+v", it)
	}
	balance(t, s, "notizie", 0)
	// The permanent index outlives the ordinary 24-hour duplicate window.
	hash, err := linkKey("https://example.org/route")
	must(t, err)
	_, err = s.do("DEL", s.prefix+"url::"+hash)
	must(t, err)
	if r := autoRun(t, s, "notizie", first); r[0].Status != "duplicate" {
		t.Fatal("published an old feed entry twice")
	}
	// A reader posted the link first. Never open a second discussion later.
	q := authorRequest(t, s, "writer", now)
	must(t, q.login("writer", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	must(t, q.post("/submit", url.Values{"title": {"Mine"}, "url": {"https://example.org/mine"}, "byline": {"named"}}))
	const mine = `{"title":"Late","url":"https://example.org/mine","summary":"Text"}`
	for range 2 {
		if r := autoRun(t, s, "notizie", mine); r[0].Status != "duplicate" {
			t.Fatal("bot duplicated a reader's story")
		}
		hash, err = linkKey("https://example.org/mine")
		must(t, err)
		_, err = s.do("DEL", s.prefix+"url::"+hash)
		must(t, err)
	}
	home := getPage(t, q.app, "/new", 200, cookie).Body.String()
	for _, want := range []string{`class="bot-badge"`, `<p class="summary">A short &lt;b&gt;summary&lt;/b&gt;.</p>`, `href="/tema/bici"`, `href="/search?q=zona:veneto"`} {
		if !strings.Contains(home, want) {
			t.Errorf("missing %s", want)
		}
	}
	if !strings.Contains(getPage(t, q.app, it.Permalink(), 200, nil).Body.String(), `class="ai-note"`) {
		t.Error("missing AI disclosure")
	}
	// An ordinary account can never use the command, and a bot only posts links.
	if s.autoPublish("writer", strings.NewReader(mine), &bytes.Buffer{}) == nil {
		t.Fatal("published as a member")
	}
	_, err = s.insert(&item{content: content{Title: "Text"}}, "notizie", "", "", now)
	refused(t, err)
	_, err = s.insert(&item{Root: it.ID, Parent: it.ID, content: content{Text: "Reply"}}, "notizie", "", "", now)
	refused(t, err)
}

func TestAutomaticPostLimit(t *testing.T) {
	s := testStore(t)
	must(t, s.createBot("notizie"))
	var in strings.Builder
	for i := range botDailyCap + 2 {
		in.WriteString(`{"title":"Story","url":"https://example.org/` + num(int64(i)) + `","summary":"Text"}` + "\n")
	}
	for i, r := range autoRun(t, s, "notizie", in.String()) {
		if want := map[bool]string{true: "published", false: "limit"}[i < botDailyCap]; r.Status != want {
			t.Fatalf("post %d: %s, want %s", i, r.Status, want)
		}
	}
	// Refused links stay available for the next day.
	res, err := s.publishAuto("notizie", autoPost{Title: "Story", Summary: "Text", URL: "https://example.org/" + num(botDailyCap)}, time.Now().Unix()+86400)
	must(t, err)
	if res.Status != "published" {
		t.Fatal(res)
	}
}

func tripValues() url.Values {
	return url.Values{"title": {"Rome to Palermo"}, "theme": {"elettrico"}, "zone": {"sicilia"},
		"route": {"Rome – Palermo"}, "distance": {"930"}, "days": {"3"}, "stops": {"Naples\nMessina"},
		"costs": {"85 euro"}, "problems": {"One broken charger"}}
}

func TestTripReport(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "writer")
	founder(t, s, "reader")
	q := authorRequest(t, s, "writer", now)
	must(t, q.login("writer", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	getPage(t, q.app, "/resoconto", 200, nil)
	for field, value := range map[string]string{"theme": "", "zone": "marte", "route": "a\nb", "distance": "-5", "days": "", "stops": "", "title": "", "costs": strings.Repeat("x", 601)} {
		f := tripValues()
		f.Set(field, value)
		q.w = httptest.NewRecorder()
		must(t, q.post("/resoconto", f))
		w := q.w.(*httptest.ResponseRecorder)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "One broken charger") {
			t.Errorf("%s: got %d or lost the other answers", field, w.Code)
		}
	}
	balance(t, s, "writer", 4096)
	q.w = httptest.NewRecorder()
	must(t, q.post("/resoconto", tripValues()))
	balance(t, s, "writer", 4092)
	it, err := s.get(1, "")
	must(t, err)
	if !it.Trip || it.Theme != "elettrico" || it.Zone != "sicilia" || !strings.Contains(it.Text, "**Distance:** 930 km") || !strings.Contains(it.Text, "## Stops\nNaples\nMessina") {
		t.Fatalf("unexpected report %q", it.Text)
	}
	if !strings.Contains(getPage(t, q.app, "/resoconti", 200, cookie).Body.String(), "Rome to Palermo") {
		t.Fatal("report missing from its list")
	}
	// Every zone in the menu can be published and searched.
	form := getPage(t, q.app, "/resoconto", 200, cookie).Body.String()
	for _, zone := range append(append([]string{}, zones...), otherContinents...) {
		if !strings.Contains(form, `<option value="`+zone+`">`) || strings.Contains(form, ">zone."+zone) {
			t.Errorf("%s missing from the form", zone)
		}
		if err := (topics{Zone: zone}).check(); err != nil {
			t.Errorf("%s: %v", zone, err)
		}
		getPage(t, q.app, "/search?q=zona:"+zone, 200, cookie)
	}
	news := &item{content: content{Title: "News", Text: "Text"}}
	_, err = s.insert(news, "writer", "", "", now)
	must(t, err)
	later := now + 200*86400
	for id, open := range map[int64]bool{1: true, news.ID: false} {
		_, err = s.insert(&item{Root: id, Parent: id, content: content{Text: "Still useful"}}, "reader", "", "", later)
		if open != (err == nil) {
			t.Errorf("comment on %d: %v", id, err)
		}
		_, err = s.run(votes, "up", later, "reader", id)
		if open != (err == nil) {
			t.Errorf("vote on %d: %v", id, err)
		}
		_, err = s.run(storySubscription, "subscribe", later, "reader", id)
		if open != (err == nil) {
			t.Errorf("subscription to %d: %v", id, err)
		}
		q.Now = later
		q.w = httptest.NewRecorder()
		err = q.post("/edit", url.Values{"id": {num(id)}, "version": {"0"}, "title": {"Updated"}, "text": {"New text"}, "price": {"0"}})
		if open != (err == nil) {
			t.Errorf("edit of %d: %v", id, err)
		}
	}
	// The vote record must outlast the longer voting period.
	ttl, err := s.do("TTL", s.prefix+"i:1:votes")
	must(t, err)
	if ttl.(int64) < 300*86400 {
		t.Fatal("votes on a report expire too early", ttl)
	}
	closed := now + tripWindow
	_, err = s.insert(&item{Root: 1, Parent: 1, content: content{Text: "Too late"}}, "reader", "", "", closed)
	refused(t, err)
	_, err = s.run(votes, "down", closed, "reader", 1, 3)
	refused(t, err)
}

func TestTopicSearch(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	for _, it := range []*item{
		{content: content{Title: "Ciclovia del Garda aperta"}, topics: topics{Theme: "bici", Zone: "veneto"}},
		{content: content{Title: "Ciclovia adriatica"}, topics: topics{Theme: "bici", Zone: "puglia"}},
		{content: content{Title: "Colonnine sul Garda"}, topics: topics{Theme: "elettrico", Zone: "veneto"}},
		{content: content{Title: "Garda in tre giorni"}, topics: topics{Theme: "bici", Zone: "veneto", Trip: true}},
		{content: content{Title: "Sentiero del lago"}, topics: topics{Theme: "piedi"}},
		{content: content{Title: "In battello sul lago"}, topics: topics{Theme: "altri-mezzi"}},
		{content: content{Title: "Giappone in treno"}, topics: topics{Theme: "altri-mezzi", Zone: "asia", Trip: true}},
	} {
		_, err := s.insert(it, "writer", "", "", now)
		must(t, err)
	}
	a, err := newApp(s, "https://example.test")
	must(t, err)
	check := func(path string, titles ...string) {
		t.Helper()
		html := getPage(t, a, path, 200, nil).Body.String()
		if n := strings.Count(html, "<article"); n != len(titles) {
			t.Errorf("%s: %d stories, want %d", path, n, len(titles))
		}
		last := -1
		for _, title := range titles {
			i := strings.Index(html, ">"+title+"</a>")
			if i <= last {
				t.Errorf("%s: %q missing or out of order", path, title)
			}
			last = i
		}
	}
	check("/search?q=garda+ciclovia", "Ciclovia del Garda aperta")
	check("/search?q=garda+tema:bici", "Garda in tre giorni", "Ciclovia del Garda aperta")
	check("/search?q=garda&theme=bici&zone=veneto&kind=resoconto", "Garda in tre giorni")
	check("/search?q=&zone=puglia&theme=", "Ciclovia adriatica")
	check("/search?q=garda+garda", "Garda in tre giorni", "Colonnine sul Garda", "Ciclovia del Garda aperta")
	check("/search?q=garda+author:writer+zona:puglia")
	check("/tema/elettrico", "Colonnine sul Garda")
	check("/tema/piedi", "Sentiero del lago")
	check("/search?q=&zone=asia&theme=", "Giappone in treno")
	check("/tema/altri-mezzi", "Giappone in treno", "In battello sul lago")
	check("/search?q=lago+tema:altri-mezzi", "In battello sul lago")
	check("/resoconti", "Giappone in treno", "Garda in tre giorni")
	getPage(t, a, "/tema/barche", 404, nil)
	getPage(t, a, "/search?q=tema:barche", 400, nil)
	getPage(t, a, "/search?q=tipo:altro", 400, nil)
	getPage(t, a, "/search?q=uno+due+tre+quattro+cinque+sei+sette+otto+nove", 400, nil)
	founder(t, s, "editor")
	_, err = s.run(moderate, "remove", now, "editor", 4, "removed")
	must(t, err)
	for _, key := range []string{"trips", "theme:bici", "zone:veneto"} {
		if rank, err := s.do("ZRANK", s.prefix+key, 4); err != nil || rank != nil {
			t.Errorf("removed report still in %s", key)
		}
	}
}

func TestTopicSearchPages(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	for range 60 {
		_, err := s.insert(&item{content: content{Title: "Garda trip"}, topics: topics{Theme: "bici"}}, "writer", "", "", now)
		must(t, err)
	}
	p := &page{request: authorRequest(t, s, "writer", now)}
	for start, want := range map[int][2]int64{0: {60, 26}, 25: {35, 26}, 50: {10, 10}, 75: {0, 0}} {
		ids, err := p.searchIDs([]string{"word:garda", "theme:bici"}, start)
		must(t, err)
		if int64(len(ids)) != want[1] || len(ids) > 0 && ids[0] != want[0] {
			t.Errorf("start %d: %v", start, ids)
		}
	}
}
