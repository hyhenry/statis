package internal

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// RSS widget: fetches an RSS 2.0 or Atom feed and returns its items in one
// simple shape.

// RSSResponseItem is one feed entry as the dashboard receives it.
type RSSResponseItem struct {
	Title       string `json:"title"`
	Link        string `json:"link"`
	Description string `json:"description"`
	PubDate     string `json:"pub_date"`
	Image       string `json:"image"`
}

// RSS 2.0 shape

type rssFeed struct {
	Channel struct {
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title          string       `xml:"title"`
	Link           string       `xml:"link"`
	Description    string       `xml:"description"`
	PubDate        string       `xml:"pubDate"`
	Enclosure      mediaEntry   `xml:"enclosure"`
	MediaContent   []mediaEntry `xml:"http://search.yahoo.com/mrss/ content"`
	MediaThumbnail []mediaEntry `xml:"http://search.yahoo.com/mrss/ thumbnail"`
}

// mediaEntry is an <enclosure>, <media:content> or <media:thumbnail>.
type mediaEntry struct {
	URL  string `xml:"url,attr"`
	Type string `xml:"type,attr"`
}

// Atom shape

type atomFeed struct {
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	Title   string     `xml:"title"`
	Links   []atomLink `xml:"link"`
	Summary string     `xml:"summary"`
	Content string     `xml:"content"`
	Updated string     `xml:"updated"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

var (
	htmlTagPattern  = regexp.MustCompile(`<[^>]*>`)
	imgSrcPattern   = regexp.MustCompile(`(?i)<img[^>]+src=["']([^"']+)["']`)
	maxFeedBodySize = int64(10 << 20) // 10 MB
)

func HandleRSSWidget(w http.ResponseWriter, r *http.Request) {
	feedURL := r.URL.Query().Get("url")
	if feedURL == "" {
		http.Error(w, "Missing url parameter", http.StatusBadRequest)
		return
	}

	resp, err := httpClient.Get(feedURL)
	if err != nil {
		http.Error(w, "Failed to fetch RSS feed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		http.Error(w, "RSS feed returned error", http.StatusBadGateway)
		return
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBodySize))
	if err != nil {
		http.Error(w, "Failed to read RSS feed", http.StatusBadGateway)
		return
	}

	items, err := ParseFeed(body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	WriteJSON(w, map[string]interface{}{"items": items})
}

// ParseFeed parses RSS 2.0 or Atom feed data.
func ParseFeed(body []byte) ([]RSSResponseItem, error) {
	var rss rssFeed
	if err := xml.Unmarshal(body, &rss); err == nil && len(rss.Channel.Items) > 0 {
		return ParseRSSItems(rss.Channel.Items), nil
	}
	var atom atomFeed
	if err := xml.Unmarshal(body, &atom); err == nil && len(atom.Entries) > 0 {
		return ParseAtomEntries(atom.Entries), nil
	}
	return nil, fmt.Errorf("failed to parse feed (not valid RSS or Atom)")
}

func ParseRSSItems(items []rssItem) []RSSResponseItem {
	result := make([]RSSResponseItem, 0, len(items))
	for _, item := range items {
		result = append(result, RSSResponseItem{
			Title:       item.Title,
			Link:        item.Link,
			Description: StripHTMLTags(item.Description),
			PubDate:     item.PubDate,
			Image:       rssItemImage(item),
		})
	}
	return result
}

func ParseAtomEntries(entries []atomEntry) []RSSResponseItem {
	result := make([]RSSResponseItem, 0, len(entries))
	for _, entry := range entries {
		description := entry.Summary
		if description == "" {
			description = entry.Content
		}
		image := atomImage(entry.Links)
		if image == "" {
			image = ExtractFirstImageURL(description)
		}
		result = append(result, RSSResponseItem{
			Title:       entry.Title,
			Link:        atomPageLink(entry.Links),
			Description: StripHTMLTags(description),
			PubDate:     entry.Updated,
			Image:       image,
		})
	}
	return result
}

// rssItemImage finds a thumbnail for an RSS item: an image enclosure, then
// media:content, then media:thumbnail, then the first <img> in the text.
func rssItemImage(item rssItem) string {
	if item.Enclosure.URL != "" && strings.HasPrefix(item.Enclosure.Type, "image/") {
		return item.Enclosure.URL
	}
	for _, media := range append(item.MediaContent, item.MediaThumbnail...) {
		if media.URL != "" {
			return media.URL
		}
	}
	return ExtractFirstImageURL(item.Description)
}

// atomPageLink returns the entry's page: its "alternate" (or untyped) link,
// falling back to the first link.
func atomPageLink(links []atomLink) string {
	for _, link := range links {
		if link.Href != "" && (link.Rel == "" || link.Rel == "alternate") {
			return link.Href
		}
	}
	if len(links) > 0 {
		return links[0].Href
	}
	return ""
}

// atomImage returns the URL of an image enclosure link, if any.
func atomImage(links []atomLink) string {
	for _, link := range links {
		if link.Href != "" && link.Rel == "enclosure" && strings.HasPrefix(link.Type, "image/") {
			return link.Href
		}
	}
	return ""
}

// ExtractFirstImageURL returns the src of the first <img> in an HTML string.
func ExtractFirstImageURL(s string) string {
	if match := imgSrcPattern.FindStringSubmatch(s); len(match) > 1 {
		return match[1]
	}
	return ""
}

// StripHTMLTags removes HTML tags from a string.
func StripHTMLTags(s string) string {
	return htmlTagPattern.ReplaceAllString(s, "")
}
