package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// One line of input for -publish. The program that collects the feeds and
// writes the summaries stays outside the site and holds its own credentials.
type autoPost struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Summary string `json:"summary"`
	Theme   string `json:"theme"`
	Zone    string `json:"zone"`
}

type autoResult struct {
	URL    string `json:"url"`
	Status string `json:"status"` // published, duplicate, limit or invalid
	ID     int64  `json:"id,omitempty"`
	Path   string `json:"path,omitempty"`
	Error  string `json:"error,omitempty"`
}

const (
	summaryLimit = 600
	botDailyCap  = 20
)

// The random key is discarded. Nobody can sign in as the bot, and its only
// way to publish is this command on the machine that can reach Redis.
func (s *store) createBot(name string) error {
	if !username.MatchString(name) {
		return bad("Use 3–16 lowercase letters, digits or underscores. Start with a letter or digit.")
	}
	_, err := s.run(accounts, "bot", time.Now().Unix(), name, digest("mz_"+token()), s.retiredID(name))
	return err
}

func (s *store) publishAuto(bot string, post autoPost, now int64) (autoResult, error) {
	out := autoResult{URL: post.URL, Status: "invalid"}
	refuse := func(err error) (autoResult, error) {
		var p *problem
		if !errors.As(err, &p) {
			return out, err
		}
		out.Error = p.message
		return out, nil
	}
	title, err := storyTitle(map[string][]string{"title": {post.Title}})
	if err != nil {
		return refuse(err)
	}
	link := strings.TrimSpace(post.URL)
	hash, err := linkKey(link)
	if err != nil {
		return refuse(err)
	}
	summary := strings.TrimSpace(post.Summary)
	if !validText(summary, summaryLimit) {
		return refuse(bad(fmt.Sprintf("Use a summary of 1–%d characters.", summaryLimit)))
	}
	t := topics{Theme: post.Theme, Zone: post.Zone}
	if err := t.check(); err != nil {
		return refuse(err)
	}
	it := &item{content: content{Title: title, URL: link, Text: summary}, topics: t}
	result, err := s.insert(it, bot, hash, "", now)
	if err != nil {
		return refuse(err)
	}
	switch {
	case result == "limit":
		out.Status = "limit"
	case result == "seen" || strings.HasPrefix(result, "duplicate:"):
		out.Status = "duplicate"
	default:
		out.Status, out.ID, out.Path = "published", it.ID, it.Permalink()
	}
	return out, nil
}

// Read one JSON object per line and report on each in the same order. An
// invalid entry never stops the rest. A database error does, because the
// outcome of that entry is unknown. Running the same input again is safe.
func (s *store) autoPublish(bot string, in io.Reader, out io.Writer) error {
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
		var post autoPost
		result := autoResult{Status: "invalid"}
		dec := json.NewDecoder(strings.NewReader(lines.Text()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&post); err != nil {
			result.Error = err.Error()
		} else if result, err = s.publishAuto(bot, post, time.Now().Unix()); err != nil {
			return err
		}
		if err := enc.Encode(result); err != nil {
			return err
		}
	}
	return lines.Err()
}
