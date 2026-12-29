package main

import (
	"net/url"
	"strings"

	"github.com/gomodule/redigo/redis"
)

// Stories can carry one theme and one zone. Both come from these fixed lists
// and stay unchanged after publication, like the community and the URL.
// Add a theme here and its label to both catalogs as "theme.<code>".
var themes = []string{"elettrico", "bici", "piedi", "altri-mezzi"}

var zones = []string{
	"abruzzo", "basilicata", "calabria", "campania", "emilia-romagna", "friuli-venezia-giulia", "lazio",
	"liguria", "lombardia", "marche", "molise", "piemonte", "puglia", "sardegna", "sicilia", "toscana",
	"trentino-alto-adige", "umbria", "valle-d-aosta", "veneto", "italia", "europa",
}

// The news script never uses these zones: they are for what people post.
var otherContinents = []string{"africa", "nord-america", "sud-america", "antartide", "asia", "oceania"}

type topics struct {
	Theme, Zone string
	Trip        bool
}

func listed(list []string, code string) bool {
	for _, v := range list {
		if v == code {
			return true
		}
	}
	return false
}

func knownZone(code string) bool {
	return listed(zones, code) || listed(otherContinents, code)
}

func (t topics) check() error {
	if t.Theme != "" && !listed(themes, t.Theme) {
		return bad("Choose a theme from the list.")
	}
	if t.Zone != "" && !knownZone(t.Zone) {
		return bad("Choose a zone from the list.")
	}
	return nil
}

func formTopics(f url.Values) (topics, error) {
	t := topics{Theme: f.Get("theme"), Zone: f.Get("zone")}
	return t, t.check()
}

func (l locale) theme(code string) string { return l.text("theme." + code) }
func (l locale) zone(code string) string  { return l.text("zone." + code) }

func (p *page) Themes() []string { return themes }

type zoneGroup struct {
	Label string
	Zones []string
}

// Menus list the Italian zones first, then the continents from Europe on.
func (p *page) ZoneGroups() []zoneGroup {
	europe := len(zones) - 1
	return []zoneGroup{
		{p.lang.text("topics.italy"), zones[:europe]},
		{p.lang.text("topics.continents"), append(zones[europe:len(zones):len(zones)], otherContinents...)},
	}
}

// Keep the reader's choice when a form comes back with a message.
func (p *page) Topics() topics {
	if p.Trip != nil {
		return p.Trip.topics
	}
	if p.Target != nil {
		return p.Target.topics
	}
	return p.Chosen
}

// A report of a real trip stays useful long after the news of the day.
// Readers can comment and vote for a year, and its author can update it.
const (
	newsWindow = 14 * 24 * 60 * 60
	tripWindow = 365 * 24 * 60 * 60
)

func (it *item) window() int64 {
	if it.Trip && it.Story() {
		return tripWindow
	}
	return newsWindow
}

func (it *item) editWindow() int64 {
	if it.Trip && it.Story() {
		return tripWindow
	}
	return editWindow
}

const maxSearchKeys = 8

// Every index is scored by publication sequence, so their intersection can
// be paged newest first. Redis visits at most the smallest of the sets.
func (p *page) searchIDs(keys []string, start int) ([]int64, error) {
	args := redis.Args{}.Add(len(keys))
	for _, key := range keys {
		args = args.Add(p.prefix + key)
	}
	ids, err := redis.Int64s(p.do("ZINTER", args.Add("AGGREGATE", "MAX")...))
	if err != nil || start >= len(ids) {
		return nil, err
	}
	// ZINTER sorts by ascending score and has no reverse option.
	out := make([]int64, 0, feedSize+1)
	for i := len(ids) - 1 - start; i >= 0 && len(out) <= feedSize; i-- {
		out = append(out, ids[i])
	}
	return out, nil
}

// A theme page and the list of trip reports are saved searches with a short
// address. Return the index and the page title.
func (l locale) topicPage(path string) (string, string) {
	if path == "/resoconti" {
		return "trips", l.text("title.trips")
	}
	if code, ok := strings.CutPrefix(path, "/tema/"); ok && listed(themes, code) {
		return "theme:" + code, l.theme(code)
	}
	return "", ""
}
