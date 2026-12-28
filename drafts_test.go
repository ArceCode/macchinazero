package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func draftRun(t *testing.T, s *store, input string) []autoResult {
	t.Helper()
	var out bytes.Buffer
	must(t, s.addDrafts("notizie", strings.NewReader(input), &out))
	var results []autoResult
	for dec := json.NewDecoder(&out); dec.More(); {
		var r autoResult
		must(t, dec.Decode(&r))
		results = append(results, r)
	}
	return results
}

func draftLine(n, extra string) string {
	return `{"title":"Route ` + n + `","url":"https://example.org/` + n + `","summary":"Text ` + n + `","theme":"bici","source":"Example"` + extra + "}\n"
}

func draftForm(id, version, action string) url.Values {
	return url.Values{"id": {id}, "version": {version}, "action": {action},
		"title": {"Edited"}, "summary": {"New text"}, "theme": {"bici"}, "zone": {"veneto"}}
}

func TestDrafts(t *testing.T) {
	s, now, key := moderatorFixture(t)
	must(t, s.createBot("notizie"))
	if s.addDrafts("alice", strings.NewReader(""), &bytes.Buffer{}) == nil {
		t.Fatal("accepted drafts from a member")
	}
	input := draftLine("1", `,"notice":"Check <b>12</b>","credit":"Source: Example, CC BY 4.0."`) +
		draftLine("2", `,"link_only":true,"original":"Another title"`) +
		draftLine("3", `,"link_only":true,"original":"ROUTE 3!"`) +
		draftLine("4", `,"expires":1`) + draftLine("5", `,"theme":"boats"`) + draftLine("6", "") + "no\n"
	var states []string
	for _, r := range draftRun(t, s, input) {
		states = append(states, r.Status)
	}
	if got := strings.Join(states, " "); got != "pending pending invalid expired invalid pending invalid" {
		t.Fatal(got)
	}
	draftRun(t, s, input) // Repeating a delivery adds nothing.

	// Home moderators see the page. Members, community moderators and guests don't.
	_, err := s.do("HSET", s.prefix+"u:david", "mod:", 1)
	must(t, err)
	session := func(name string) (*request, *http.Cookie) {
		q := authorRequest(t, s, name, now)
		must(t, q.login(name, key))
		return q, q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	}
	for _, name := range []string{"alice", "elena"} { // alice founded a community.
		q, cookie := session(name)
		if strings.Contains(getPage(t, q.app, "/account", 200, cookie).Body.String(), `"/bozze"`) {
			t.Fatalf("%s can see the account link", name)
		}
		refused(t, q.post("/bozze", url.Values{"action": {"collect"}}))
		getPage(t, q.app, "/bozze", 404, cookie)
		if strings.Contains(getPage(t, q.app, "/", 200, cookie).Body.String(), `"/bozze"`) {
			t.Fatalf("%s can see the link", name)
		}
		refused(t, q.post("/bozze", draftForm("1", "1", "publish")))
		_, err := s.run(draftScript, "reject", now, name, 1, 1)
		refused(t, err)
	}
	q, cookie := session("david")
	getPage(t, q.app, "/bozze", 303, nil)
	if !strings.Contains(getPage(t, q.app, "/", 200, cookie).Body.String(), "3 news items to approve") {
		t.Fatal("missing alert")
	}
	if !strings.Contains(getPage(t, q.app, "/account", 200, cookie).Body.String(), `<a href="/bozze">News to approve (3)</a>`) {
		t.Fatal("missing account link")
	}
	doc := getPage(t, q.app, "/bozze", 200, cookie).Body.String()
	for _, want := range []string{"Check &lt;b&gt;12&lt;/b&gt;", "CC BY 4.0.", `href="https://example.org/2"`, `name="version" value="1"`} {
		if !strings.Contains(doc, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Count(doc, `<article`) != 3 || strings.Count(doc, `name="summary"`) != 2 {
		t.Fatal("wrong drafts or an editable link-only summary")
	}

	post := func(f url.Values) string {
		t.Helper()
		q.w = httptest.NewRecorder()
		must(t, q.post("/bozze", f))
		return q.w.Header().Get("Location")
	}
	// Reject, restore and publish with changes. The credit always stays.
	post(draftForm("1", "1", "reject"))
	refused(t, q.post("/bozze", draftForm("1", "2", "publish")))
	if r := draftRun(t, s, draftLine("1", "")); r[0].Status != "rejected" {
		t.Fatal(r)
	}
	if doc := getPage(t, q.app, "/bozze", 200, cookie).Body.String(); !strings.Contains(doc, `value="restore"`) {
		t.Fatal("cannot restore")
	}
	post(url.Values{"id": {"1"}, "action": {"restore"}})
	refused(t, q.post("/bozze", draftForm("1", "1", "publish"))) // An old page.
	long := draftForm("1", "3", "publish")
	long.Set("summary", strings.Repeat("x", 590))
	refused(t, q.post("/bozze", long))
	if to := post(draftForm("1", "3", "publish")); to != "/bozze?done=published&id=1" {
		t.Fatal(to)
	}
	it, err := s.get(1, "")
	must(t, err)
	if it.Title != "Edited" || it.Text != "New text Source: Example, CC BY 4.0." || it.Zone != "veneto" || it.Author != "notizie" {
		t.Fatalf("%+v", it)
	}
	if r := draftRun(t, s, draftLine("1", "")); r[0].Status != "published" || r[0].Path != "/item/1" {
		t.Fatal(r)
	}

	// A link-only draft ignores a submitted summary and keeps its own title.
	same := draftForm("2", "1", "publish")
	same.Set("title", "another TITLE")
	refused(t, q.post("/bozze", same))
	post(draftForm("2", "1", "publish"))
	if it, err = s.get(2, ""); err != nil || it.Text != "Text 2" {
		t.Fatal(it, err)
	}

	// Another post took the link while the draft was waiting.
	if r := autoRun(t, s, "notizie", `{"title":"Six","url":"https://example.org/6","summary":"Text"}`); r[0].Status != "published" {
		t.Fatal(r)
	}
	if to := post(draftForm("3", "1", "publish")); !strings.HasPrefix(to, "/bozze?done=duplicate") {
		t.Fatal(to)
	}
	if doc := getPage(t, q.app, "/bozze", 200, cookie).Body.String(); strings.Contains(doc, "<article") {
		t.Fatal("decided drafts are still waiting")
	}
}

func TestDraftRaceAndLimit(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	must(t, s.createBot("notizie"))
	draftRun(t, s, draftLine("1", "")+draftLine("2", "")+draftLine("3", ""))
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		q := authorRequest(t, s, "operator", now)
		wg.Go(func() {
			action := "publish"
			if i%2 == 1 {
				action = "reject"
			}
			errs[i] = q.post("/bozze", draftForm("1", "1", action))
		})
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		} else {
			refused(t, err)
		}
	}
	if won != 1 {
		t.Fatalf("%d decisions on one draft", won)
	}

	// An interrupted publication can be repeated, but never posts twice.
	_, err := s.run(draftScript, "claim", now, "operator", 2, 1, "Title", "Text", "bici", "")
	must(t, err)
	q := authorRequest(t, s, "operator", now)
	refused(t, q.post("/bozze", draftForm("2", "2", "publish")))
	q.Now = now + 60
	must(t, q.post("/bozze", draftForm("2", "2", "publish")))

	// The daily limit keeps the draft and its changes for later.
	_, err = s.do("SET", s.prefix+"story:notizie:"+num(q.Now/86400), botDailyCap)
	must(t, err)
	q.w = httptest.NewRecorder()
	must(t, q.post("/bozze", draftForm("3", "1", "publish")))
	d, err := s.loadDrafts([]int64{3})
	must(t, err)
	if to := q.w.Header().Get("Location"); !strings.HasPrefix(to, "/bozze?done=limit") || d[0].Title != "Edited" {
		t.Fatal(to, d[0])
	}
	q.Now += 86400
	must(t, q.post("/bozze", draftForm("3", num(d[0].Version), "publish")))

	// Expired drafts can't be published any more.
	draftRun(t, s, draftLine("4", `,"expires":`+num(time.Now().Unix()+3600)))
	q.Now = time.Now().Unix() + 3600
	refused(t, q.post("/bozze", draftForm("4", "1", "publish")))
}

func TestCollection(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	q := authorRequest(t, s, "operator", now)
	collect := url.Values{"action": {"collect"}}
	await := func(at int64) string {
		t.Helper()
		state, err := s.run(collectionScript, "await", at, collectionStale)
		must(t, err)
		return state
	}
	report := func(at int64, json string) {
		t.Helper()
		must(t, s.reportCollection(strings.NewReader(json), at))
	}
	info := func(at int64) *collection {
		t.Helper()
		c, err := s.collection(at)
		must(t, err)
		return c
	}
	if c := info(now); c.Ready() || c.Running() || c.Interrupted() || c.Exhausted() {
		t.Fatalf("%+v", c)
	}
	refused(t, q.post("/bozze", collect)) // Nobody is listening.
	if await(now) != "wait" || !info(now).Ready() {
		t.Fatal("not ready")
	}
	must(t, q.post("/bozze", collect))
	refused(t, q.post("/bozze", collect))
	if await(now) != "start" || await(now) != "wait" || !info(now).Running() {
		t.Fatal("a request must start exactly one run")
	}
	refused(t, q.post("/bozze", collect))
	// A scheduled run reports in the same way, and covers a request.
	report(now, `{"state":"running","started":1,"checked":2,"total":5}`)
	_, err := s.do("SET", s.prefix+"collection-request", now)
	must(t, err)
	if await(now) != "wait" || info(now).Requested {
		t.Fatal("overlapping run")
	}
	if c := info(now + collectionStale); c.Running() || !c.Interrupted() || c.Total != 5 {
		t.Fatalf("%+v", c)
	}
	report(now, `{"state":"done","drafts":2,"used":60,"limit":60,"resets":`+num(now+100)+`,"message":"Down: <b>"}`)
	refused(t, q.post("/bozze", collect))
	if c := info(now); !c.Exhausted() || c.Ready() || c.Drafts != 2 || c.Total != 0 {
		t.Fatalf("%+v", c)
	}
	if c := info(now + 100); c.Exhausted() || c.UsedToday() != 0 || !c.Ready() {
		t.Fatalf("%+v", c)
	}
	q.Now = now + 100
	must(t, q.post("/bozze", collect))
	for _, bad := range []string{"", "{}", `{"state":"running","command":"x"}`, `{"state":"done","message":"` + strings.Repeat("x", 501) + `"}`} {
		if s.reportCollection(strings.NewReader(bad), now) == nil {
			t.Errorf("accepted %.40q", bad)
		}
	}
	_, err = s.run(collectionScript, "request", now, collectionStale, "alice")
	refused(t, err)
}
