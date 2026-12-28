package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gomodule/redigo/redis"
)

var draftScript = script("drafts", "authority")

const (
	draftLifetime = 5 * 86400  // Unless the script sends an earlier or later date.
	draftMaximum  = 30 * 86400 // Also how long a decision is remembered.
	draftLimit    = 500
	draftRejected = 25
)

// One line of input for -draft. Everything beyond autoPost helps a moderator
// decide, apart from the credit, which is published after the summary.
type draftPost struct {
	autoPost
	Source   string `json:"source"`
	Original string `json:"original"`
	Notice   string `json:"notice"`
	Credit   string `json:"credit"`
	LinkOnly bool   `json:"link_only"` // The summary can't be changed.
	Expires  int64  `json:"expires"`
}

type draft struct {
	ID, Version int64
	draftPost
}

func (d *draft) SummaryLimit() int {
	if d.Credit == "" {
		return summaryLimit
	}
	return summaryLimit - len([]rune(d.Credit)) - 1
}

// Check the title, the topics and the text as it will appear on the site.
func (d *draftPost) check() error {
	d.Title, d.Summary, d.Credit = strings.TrimSpace(d.Title), strings.TrimSpace(d.Summary), strings.TrimSpace(d.Credit)
	if _, err := storyTitle(url.Values{"title": {d.Title}}); err != nil {
		return err
	}
	if d.LinkOnly && slices.Equal(terms(d.Title), terms(d.Original)) {
		return bad("Write a title different from the original one.")
	}
	if d.Summary == "" || !validText(d.published(), summaryLimit) {
		return bad("Use 1–600 characters for the summary, including the credit.")
	}
	t := topics{Theme: d.Theme, Zone: d.Zone}
	return t.check()
}

func (d *draftPost) published() string {
	return strings.TrimSpace(d.Summary + " " + d.Credit)
}

func (s *store) addDraft(bot string, d *draftPost, now int64) (autoResult, error) {
	out := autoResult{URL: d.URL, Status: "invalid"}
	d.URL = strings.TrimSpace(d.URL)
	hash, err := linkKey(d.URL)
	if err == nil {
		err = d.check()
	}
	if err == nil && (!validText(d.Source, 100) || len(d.Original) > 2000 || len(d.Notice) > 2000) {
		err = bad("Invalid draft details.")
	}
	if err != nil {
		var p *problem
		if !errors.As(err, &p) {
			return out, err
		}
		out.Error = p.message
		return out, nil
	}
	if d.Expires == 0 {
		d.Expires = now + draftLifetime
	}
	d.Expires = min(d.Expires, now+draftMaximum)
	state, err := s.run(draftScript, "add", now, bot, hash, d.Expires, d.Expires+draftMaximum, draftLimit,
		d.Title, d.URL, d.Summary, d.Theme, d.Zone, d.Source, d.Original, d.Notice, d.Credit, d.LinkOnly)
	if err != nil {
		return out, err
	}
	var id string
	out.Status, id, _ = strings.Cut(state, ":")
	if out.ID = number(id); out.ID != 0 {
		out.Path = "/item/" + id
	}
	return out, nil
}

// Same contract as autoPublish. Sending a known draft again changes nothing
// and reports what the moderators decided.
func (s *store) addDrafts(bot string, in io.Reader, out io.Writer) error {
	user, err := s.lookup(bot)
	if err != nil {
		return err
	}
	if !user.Bot {
		return fmt.Errorf("%s is not a bot account, create one with -bot", bot)
	}
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, 64<<10)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for lines.Scan() {
		if strings.TrimSpace(lines.Text()) == "" {
			continue
		}
		var d draftPost
		result := autoResult{Status: "invalid"}
		dec := json.NewDecoder(strings.NewReader(lines.Text()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&d); err != nil {
			result.Error = err.Error()
		} else if result, err = s.addDraft(bot, &d, time.Now().Unix()); err != nil {
			return err
		}
		if err := enc.Encode(result); err != nil {
			return err
		}
	}
	return lines.Err()
}

// A draft can lapse between reading the index and its fields. Skip it.
func (s *store) loadDrafts(ids []int64) ([]*draft, error) {
	c := s.primary.Get()
	defer c.Close()
	var out []*draft
	for _, id := range ids {
		if err := c.Send("HGETALL", s.prefix+"draft:"+num(id)); err != nil {
			return nil, err
		}
	}
	if err := c.Flush(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		m, err := redis.StringMap(c.Receive())
		if err != nil {
			return nil, err
		}
		if m["state"] == "" {
			continue
		}
		out = append(out, &draft{ID: id, Version: number(m["version"]), draftPost: draftPost{
			autoPost: autoPost{Title: m["title"], URL: m["url"], Summary: m["summary"], Theme: m["theme"], Zone: m["zone"]},
			Source:   m["source"], Original: m["original"], Notice: m["notice"], Credit: m["credit"],
			LinkOnly: m["link_only"] == "1", Expires: number(m["expires"])}})
	}
	return out, nil
}

func (p *page) draftPage(args url.Values, n int64) error {
	if !p.User.HomeModerator() {
		return missing()
	}
	p.View, p.Title = "drafts", p.lang.text("title.drafts")
	switch done := args.Get("done"); done {
	case "published", "rejected", "restored", "duplicate", "limit", "requested":
		p.Message, p.Mode = p.lang.text("drafts.done_"+done), done
		if done == "published" {
			p.DraftStory = number(args.Get("id"))
		}
	}
	ids, err := redis.Int64s(p.do("ZRANGEBYSCORE", p.prefix+"drafts", "("+num(p.Now), "+inf"))
	if err != nil {
		return err
	}
	// The index is ordered by deadline. Show the latest arrivals first.
	slices.Sort(ids)
	slices.Reverse(ids)
	start := min((n-1)*feedSize, int64(len(ids)))
	ids = ids[start:min(start+feedSize+1, int64(len(ids)))]
	// The outcome of the last action doesn't belong in the pager links.
	more := len(ids) > feedSize
	if n > 1 {
		p.Prev = "/bozze?page=" + num(n-1)
	}
	if more {
		p.Next, ids = "/bozze?page="+num(n+1), ids[:feedSize]
	}
	if p.Drafts, err = p.loadDrafts(ids); err != nil {
		return err
	}
	if n > 1 {
		return nil
	}
	if p.Collection, err = p.collection(p.Now); err != nil {
		return err
	}
	if ids, err = redis.Int64s(p.do("ZREVRANGE", p.prefix+"drafts-rejected", 0, draftRejected-1)); err != nil {
		return err
	}
	p.Rejected, err = p.loadDrafts(ids)
	return err
}

func (q *request) decideDraft(f url.Values) error {
	if !q.User.HomeModerator() {
		return missing()
	}
	if f.Get("action") == "collect" {
		return q.requestCollection()
	}
	id, err := parseID(f.Get("id"))
	if err != nil {
		return err
	}
	version := number(f.Get("version"))
	switch f.Get("action") {
	case "reject":
		if _, err := q.run(draftScript, "reject", q.Now, q.viewer(), id, version); err != nil {
			return err
		}
		return q.redirect("/bozze?done=rejected")
	case "restore":
		expires := q.Now + draftLifetime
		if _, err := q.run(draftScript, "restore", q.Now, q.viewer(), id, version, expires, expires+draftMaximum); err != nil {
			return err
		}
		return q.redirect("/bozze?done=restored")
	case "publish":
	default:
		return bad("Unknown decision.")
	}
	found, err := q.loadDrafts([]int64{id})
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return bad("This draft is no longer available.")
	}
	d := found[0]
	d.Title, d.Theme, d.Zone = f.Get("title"), f.Get("theme"), f.Get("zone")
	if !d.LinkOnly {
		d.Summary = strings.Join(strings.Fields(f.Get("summary")), " ")
	}
	if err := d.check(); err != nil {
		return err
	}
	// Reserve the draft before publishing it, so nobody else can publish or
	// reject it meanwhile. An interrupted attempt can be repeated after a
	// minute. The permanent index of bot links prevents a second story.
	claim, err := q.run(draftScript, "claim", q.Now, q.viewer(), id, version, d.Title, d.Summary, d.Theme, d.Zone)
	if err != nil {
		return err
	}
	bot, version := splitClaim(claim)
	post := d.autoPost
	post.Summary = d.published()
	result, err := q.publishAuto(bot, post, q.Now)
	if err != nil {
		return err // The outcome is unknown. The reservation expires by itself.
	}
	state := result.Status
	if state == "limit" || state == "invalid" {
		state = "pending"
	}
	if _, err := q.run(draftScript, "finish", q.Now, id, version, state, result.ID); err != nil {
		return err
	}
	if result.Status == "invalid" {
		return bad(result.Error)
	}
	return q.redirect("/bozze?done=" + result.Status + "&id=" + num(result.ID))
}

func splitClaim(claim string) (string, int64) {
	bot, version, _ := strings.Cut(claim, ":")
	return bot, number(version)
}
