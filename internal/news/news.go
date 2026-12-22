// Package news fetches the announcements worth reading before a system update.
package news

import (
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Feed is one RSS source.
type Feed struct {
	Name string
	URL  string
}

// Feeds are Arch's news, where manual interventions are announced, and ours.
var Feeds = []Feed{
	{"Arch Linux", "https://archlinux.org/feeds/news/"},
	{"Berserk Arch", "https://berserkarch.org/rss.xml"},
}

// Item is one announcement.
type Item struct {
	Source, Title, Link string
	Date                time.Time
}

var client = &http.Client{Timeout: 10 * time.Second}

// Since returns the items published after t, newest first. A feed that can't
// be read is reported in the error; the items of the others are still returned.
func Since(t time.Time) ([]Item, error) {
	type result struct {
		items []Item
		err   error
	}
	results := make([]result, len(Feeds))
	done := make(chan struct{})
	for i, f := range Feeds {
		go func() {
			results[i].items, results[i].err = fetch(f)
			done <- struct{}{}
		}()
	}
	for range Feeds {
		<-done
	}

	var items []Item
	var errs []error
	for i, r := range results {
		if r.err != nil {
			errs = append(errs, fmt.Errorf("%s news: %w", Feeds[i].Name, r.err))
		}
		for _, it := range r.items {
			if it.Date.After(t) {
				items = append(items, it)
			}
		}
	}
	slices.SortStableFunc(items, func(a, b Item) int { return b.Date.Compare(a.Date) })
	return items, errors.Join(errs...)
}

func fetch(f Feed) ([]Item, error) {
	resp, err := client.Get(f.URL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var rss struct {
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			PubDate string `xml:"pubDate"`
		} `xml:"channel>item"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&rss); err != nil {
		return nil, err
	}
	var items []Item
	for _, it := range rss.Items {
		date, err := time.Parse(time.RFC1123Z, it.PubDate)
		if err != nil {
			if date, err = time.Parse(time.RFC1123, it.PubDate); err != nil {
				continue
			}
		}
		items = append(items, Item{f.Name, clean(it.Title), clean(it.Link), date})
	}
	return items, nil
}

// clean keeps a feed from sending control sequences to the terminal.
func clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s))
}
