package main

import (
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

// The same few questions for everyone make reports quick to write and easy
// to compare. The answers become ordinary story text, so editing, export,
// RSS and account closure need no special cases.
type tripForm struct {
	Title, Route, Distance, Days, Vehicle, Stops, Costs, Problems, Notes string
	topics
}

type tripField struct {
	name  string
	value *string
	limit int
	lines bool
	must  bool
}

func (t *tripForm) fields() []tripField {
	return []tripField{
		{"route", &t.Route, 200, false, true},
		{"distance", &t.Distance, 6, false, true},
		{"days", &t.Days, 3, false, true},
		{"vehicle", &t.Vehicle, 120, false, false},
		{"stops", &t.Stops, 1200, true, true},
		{"costs", &t.Costs, 600, true, true},
		{"problems", &t.Problems, 800, true, true},
		{"notes", &t.Notes, 1500, true, false},
	}
}

func readTrip(f url.Values) *tripForm {
	t := &tripForm{Title: strings.TrimSpace(f.Get("title"))}
	for _, field := range t.fields() {
		*field.value = strings.TrimSpace(strings.ReplaceAll(f.Get(field.name), "\r\n", "\n"))
	}
	t.Theme, t.Zone, t.Trip = f.Get("theme"), f.Get("zone"), true
	return t
}

func wholeNumber(s string) bool {
	return s != "" && s[0] != '0' && strings.Trim(s, "0123456789") == ""
}

func (t *tripForm) check() error {
	if err := t.topics.check(); err != nil {
		return err
	}
	if t.Theme == "" || t.Zone == "" {
		return bad("Choose the theme and the zone of your trip.")
	}
	for _, field := range t.fields() {
		v := *field.value
		if v == "" {
			if field.must {
				return bad("Fill in every required field of the report.")
			}
			continue
		}
		if !validText(v, field.limit) || !field.lines && strings.ContainsAny(v, "\n\r\t") {
			return bad("One of the answers is too long or contains invalid characters.")
		}
	}
	if !wholeNumber(t.Distance) || !wholeNumber(t.Days) {
		return bad("Use whole numbers for distance and days.")
	}
	return nil
}

func (t *tripForm) text(l locale) string {
	var b strings.Builder
	line := func(key, value string) {
		if value != "" {
			b.WriteString("**" + l.text(key) + ":** " + value + "\n")
		}
	}
	line("trip.route", t.Route)
	line("trip.distance", t.Distance+" km")
	line("trip.days", t.Days)
	line("trip.vehicle", t.Vehicle)
	block := func(key, value string) {
		if value != "" {
			b.WriteString("\n## " + l.text(key) + "\n" + value + "\n")
		}
	}
	block("trip.stops", t.Stops)
	block("trip.costs", t.Costs)
	block("trip.problems", t.Problems)
	block("trip.notes", t.Notes)
	return strings.TrimSpace(b.String())
}

func (q *request) tripPage(code int, t *tripForm, message string) error {
	p := &page{request: q, View: "trip", Path: "/resoconto", Title: q.lang.text("title.trip"), Trip: t, Message: message}
	if q.User == nil {
		p.View, p.Return = "login", "/resoconto"
	}
	return q.render(code, p)
}

func (q *request) submitTrip(f url.Values) error {
	t := readTrip(f)
	title, err := storyTitle(f)
	if err == nil {
		err = t.check()
	}
	text := t.text(q.lang)
	// All fields at their limits still fit the base price.
	if err == nil && utf8.RuneCountInString(text) > linkTextLimit {
		err = bad("One of the answers is too long or contains invalid characters.")
	}
	// Check the balance before decoding, and again when charging for the report.
	files := q.photoFiles()
	if err == nil && (len(files) > 0 || q.trackFile() != nil) && q.User.Balance < baseStoryPrice {
		err = bad("Not enough streetcred.")
	}
	var photos photoList
	if err == nil {
		photos, err = q.savePhotos(files)
	}
	var route *track
	if err == nil {
		route, err = q.saveTrack(q.trackFile())
	}
	if err == nil {
		it := &item{content: content{Title: title, Text: text}, topics: t.topics, Photos: photos, Track: route}
		err = q.publishItem(it, "", url.Values{"byline": {"named"}, "text": {text}})
	}
	if q.postRequest() {
		// The page keeps the answers and the photos, and shows the reason.
		if wait, ok := err.(postCooldown); ok {
			return &problem{http.StatusTooManyRequests, wait.message(q.lang)}
		}
		return err
	}
	// Return the answers with the reason, including a short cooldown.
	switch refusal := err.(type) {
	case *problem:
		return q.tripPage(refusal.code, t, q.lang.problem(refusal.message))
	case postCooldown:
		return q.tripPage(http.StatusTooManyRequests, t, refusal.message(q.lang))
	}
	return err
}
