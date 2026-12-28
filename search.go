package main

import (
	"net/url"
	"strings"
	"unicode"

	"github.com/gomodule/redigo/redis"
)

// The form can send the theme, zone and kind separately. Fold them into the
// query, so one line describes the search and works as a shared link.
func searchQuery(args url.Values) string {
	parts := strings.Fields(args.Get("q"))
	for _, filter := range []struct{ field, tag string }{{"theme", "tema:"}, {"zone", "zona:"}, {"kind", "tipo:"}} {
		if v := args.Get(filter.field); v != "" {
			parts = append(parts, filter.tag+v)
		}
	}
	return strings.Join(parts, " ")
}

// A story must match every word and filter.
func searchKeys(query string) ([]string, error) {
	var keys []string
	add := func(key string) {
		if !listed(keys, key) {
			keys = append(keys, key)
		}
	}
	for _, part := range strings.Fields(query) {
		tag, value, filter := strings.Cut(part, ":")
		if filter {
			value = strings.ToLower(value)
			switch strings.ToLower(tag) {
			case "site":
				name := searchDomain(value)
				if name == "" {
					return nil, bad("Enter a domain such as site:example.com without a protocol or path.")
				}
				add("domain:" + name)
				continue
			case "author":
				if !username.MatchString(value) {
					return nil, bad("Enter a username such as author:marta.")
				}
				add("by-stories:" + value)
				continue
			case "tema":
				if !listed(themes, value) {
					return nil, bad("Choose a theme from the list.")
				}
				add("theme:" + value)
				continue
			case "zona":
				if !listed(zones, value) {
					return nil, bad("Choose a zone from the list.")
				}
				add("zone:" + value)
				continue
			case "tipo":
				if value != "resoconto" {
					return nil, bad("Use tipo:resoconto to find trip reports.")
				}
				add("trips")
				continue
			}
		}
		for _, word := range terms(part) {
			add("word:" + word)
		}
	}
	if len(keys) == 0 {
		return nil, bad("Search for a word of at least two characters.")
	}
	if len(keys) > maxSearchKeys {
		return nil, bad("Use up to eight words and filters.")
	}
	return keys, nil
}

// Match the submitted hostname exactly, treating www as an alias. Paths,
// query parameters and other subdomains never contribute search keys.
func searchDomain(host string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if len(host) > 253 || !strings.Contains(host, ".") {
		return ""
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return ""
		}
		for _, r := range label {
			if r != '-' && !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) {
				return ""
			}
		}
	}
	return strings.TrimPrefix(host, "www.")
}

func storyDomain(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return searchDomain(u.Hostname())
}

var domainUpgrade = script("domain_upgrade", "front")

// URLs live on body shards. Read one batch in Go and let the primary commit
// the index entries and cursor together before returning the next IDs.
func (s *store) upgradeDomains() error {
	c := s.primary.Get()
	defer c.Close()
	args := []any{s.prefix}
	for {
		batch, err := redis.Int64s(domainUpgrade.Do(c, args...))
		if err != nil || len(batch) == 0 {
			return err
		}
		stories, err := s.items(batch[2:], "")
		if err != nil {
			return err
		}
		args = append(args[:1], batch[0], batch[1])
		for _, story := range stories {
			if name := storyDomain(story.URL); name != "" {
				args = append(args, story.ID, name)
			}
		}
	}
}
