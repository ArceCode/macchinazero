package main

import (
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/gomodule/redigo/redis"
)

var collectionScript = script("collection", "authority")

const (
	collectionPoll  = 2 * time.Second
	collectionStale = 300 // The script reports after every article.
)

// What the news script says about its latest run. The site only leaves a
// request in Redis. It never starts a program, reads the feeds or holds the
// key of the language model.
type collection struct {
	State     string `json:"state" redis:"state"` // running, done or failed
	Started   int64  `json:"started" redis:"started"`
	Checked   int    `json:"checked" redis:"checked"`
	Total     int    `json:"total" redis:"total"`
	Drafts    int    `json:"drafts" redis:"drafts"`
	Discarded int    `json:"discarded" redis:"discarded"`
	Used      int    `json:"used" redis:"used"`
	Limit     int    `json:"limit" redis:"limit"`
	Resets    int64  `json:"resets" redis:"resets"` // When the daily limit starts again.
	Message   string `json:"message" redis:"message"`

	Updated   int64 `json:"-" redis:"updated"`
	Requested bool  `json:"-" redis:"-"`
	Listening bool  `json:"-" redis:"-"`
	now       int64
}

func (c *collection) Running() bool {
	return c.State == "running" && c.Updated+collectionStale > c.now
}

func (c *collection) Interrupted() bool { return c.State == "running" && !c.Running() }

func (c *collection) UsedToday() int {
	if c.now >= c.Resets {
		return 0
	}
	return c.Used
}

func (c *collection) Exhausted() bool { return c.Limit > 0 && c.UsedToday() >= c.Limit }

func (c *collection) Ready() bool {
	return c.Listening && !c.Requested && !c.Running() && !c.Exhausted()
}

func (s *store) collection(now int64) (*collection, error) {
	c := s.primary.Get()
	defer c.Close()
	info := &collection{now: now}
	for _, cmd := range [][]any{{"HGETALL", "collection"}, {"EXISTS", "collection-request"}, {"EXISTS", "collection-listener"}} {
		if err := c.Send(cmd[0].(string), s.prefix+cmd[1].(string)); err != nil {
			return nil, err
		}
	}
	if err := c.Flush(); err != nil {
		return nil, err
	}
	fields, err := redis.Values(c.Receive())
	if err != nil {
		return nil, err
	}
	if err := redis.ScanStruct(fields, info); err != nil {
		return nil, err
	}
	if info.Requested, err = redis.Bool(c.Receive()); err != nil {
		return nil, err
	}
	info.Listening, err = redis.Bool(c.Receive())
	return info, err
}

func (s *store) reportCollection(in io.Reader, now int64) error {
	var r collection
	dec := json.NewDecoder(io.LimitReader(in, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return err
	}
	if r.State != "running" && r.State != "done" && r.State != "failed" || r.Message != "" && !validText(r.Message, 500) {
		return errors.New("invalid collection report")
	}
	r.Updated = now
	_, err := s.do("HSET", redis.Args{}.Add(s.prefix+"collection").AddFlat(&r)...)
	return err
}

// Return when a moderator asks for a collection. A request made while another
// run is reporting its progress is dropped, because that run covers it.
func (s *store) awaitCollection() error {
	for {
		state, err := s.run(collectionScript, "await", time.Now().Unix(), collectionStale)
		if err != nil || state == "start" {
			return err
		}
		time.Sleep(collectionPoll)
	}
}

func (q *request) requestCollection() error {
	if _, err := q.run(collectionScript, "request", q.Now, collectionStale, q.viewer()); err != nil {
		return err
	}
	return q.redirect("/bozze?done=requested")
}
