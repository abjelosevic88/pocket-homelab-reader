package server

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-reader/internal/store"
)

// Listed fields only (pocket:records, docs/records.md in pocket-homelab-core):
// what a reader that analyses (Pocket Insights) may read. Titles, the site
// and its domain, the dates saved, read, starred and archived, read progress,
// tags, word counts and how many highlights; never an article's text, its
// excerpt, the person's notes, AI summaries, highlights' text or full web
// addresses (a link may carry a token). Unread feed posts are left out: only
// what the person saved, read, starred or highlighted.

// recordsRoute answers LinkAllows and Offer (they need no store).
var recordsRoute = &core.Records{}

// recArticle is one article as the records route lists it.
type recArticle struct {
	ID          int64    `json:"id"`
	Title       string   `json:"title"`
	Site        string   `json:"site"`   // the site's name (or its feed's)
	Domain      string   `json:"domain"` // the page's host, without www.
	FeedID      *int64   `json:"feed_id"`
	Feed        string   `json:"feed"` // the feed's name, for a feed post
	Kind        string   `json:"kind"` // page (saved from the web) | post (from a feed)
	Status      string   `json:"status"`
	Saved       bool     `json:"saved"`
	Read        bool     `json:"read"`
	Starred     bool     `json:"starred"`
	Archived    bool     `json:"archived"`
	Date        string   `json:"date"` // read, else saved, else added
	PublishedAt string   `json:"published_at"`
	AddedAt     string   `json:"added_at"`
	SavedAt     string   `json:"saved_at"`
	ReadAt      string   `json:"read_at"`
	StarredAt   string   `json:"starred_at"`
	ArchivedAt  string   `json:"archived_at"`
	UpdatedAt   string   `json:"updated_at"`
	Progress    float64  `json:"progress"` // 0–1
	Words       int      `json:"words"`
	Minutes     int      `json:"minutes"` // reading time at 230 words a minute
	Tags        []string `json:"tags"`
	Highlights  int      `json:"highlights"`
	Lang        string   `json:"lang"`
	MediaType   string   `json:"media_type"`
	Source      string   `json:"source"`

	// never listed (the contract test checks they do not leave)
	Excerpt string `json:"excerpt"`
	Note    string `json:"note"`
	URL     string `json:"url"`
}

type recFeed struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Domain    string `json:"domain"`
	Folder    string `json:"folder"`
	Kind      string `json:"kind"`
	Paused    bool   `json:"paused"`
	Posts     int    `json:"posts"`
	Unread    int    `json:"unread"`
	CreatedAt string `json:"created_at"`

	URL string `json:"url"` // never listed
}

var recordFields = map[string][]string{
	"article": {"id", "title", "site", "domain", "feed_id", "feed", "kind", "status", "saved", "read", "starred", "archived",
		"date", "published_at", "added_at", "saved_at", "read_at", "starred_at", "archived_at", "updated_at",
		"progress", "words", "minutes", "tags[]", "highlights", "lang", "media_type", "source"},
	"highlight": {"id", "article_id", "color", "position", "created_at", "updated_at"},
	"feed":      {"id", "title", "domain", "folder", "kind", "paused", "posts", "unread", "created_at"},
}

func (s *Server) records() *core.Records {
	return &core.Records{
		Schema: "1",
		Meta: func(r *http.Request) (map[string]any, error) {
			return map[string]any{"app": "pocket-reader", "version": Version, "words_per_minute": 230}, nil
		},
		Kinds: []core.RecordKind{
			{Kind: "article", Fields: recordFields["article"], List: s.listArticleRecords},
			{Kind: "highlight", Fields: recordFields["highlight"], List: s.listHighlightRecords},
			{Kind: "feed", Fields: recordFields["feed"], List: s.listFeedRecords},
		},
	}
}

func (s *Server) listArticleRecords(r *http.Request) (map[string]any, error) {
	list, err := s.store.ListEngaged(r.Context(), actorID(r.Context()))
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(list))
	for _, a := range list {
		e := recArticle{ID: a.ID, Title: a.Title, Site: a.SiteName, Domain: hostOf(a.URL), FeedID: a.FeedID, Kind: "page",
			Saved: a.Saved, Read: a.Read, Starred: a.Starred, Archived: a.Archived,
			PublishedAt: a.PublishedAt, AddedAt: a.AddedAt, SavedAt: a.SavedAt, ReadAt: a.ReadAt, StarredAt: a.StarredAt,
			ArchivedAt: a.ArchivedAt, UpdatedAt: a.UpdatedAt, Progress: a.Progress, Words: a.Words, Minutes: a.Minutes(),
			Tags: store.SplitTags(a.Tags), Highlights: a.Highlights, Lang: a.Lang, MediaType: a.MediaType, Source: a.Source,
			Excerpt: a.Excerpt, Note: a.Note, URL: a.URL}
		if e.Tags == nil {
			e.Tags = []string{}
		}
		if a.FeedID != nil {
			e.Kind, e.Feed = "post", a.FeedTitle
		}
		switch {
		case a.Archived:
			e.Status = "archived"
		case a.Read:
			e.Status = "read"
		case a.Progress > 0:
			e.Status = "reading"
		default:
			e.Status = "unread"
		}
		e.Date = firstNonEmpty(a.ReadAt, a.SavedAt, a.StarredAt, a.AddedAt)
		out[strconv.FormatInt(a.ID, 10)] = e
	}
	return out, nil
}

func (s *Server) listHighlightRecords(r *http.Request) (map[string]any, error) {
	list, err := s.store.ListHighlightMarks(r.Context(), actorID(r.Context()))
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(list))
	for _, h := range list {
		out[strconv.FormatInt(h.ID, 10)] = h
	}
	return out, nil
}

func (s *Server) listFeedRecords(r *http.Request) (map[string]any, error) {
	ctx := r.Context()
	uid := actorID(ctx)
	folders := s.folderNames(ctx, uid)
	feeds, err := s.store.ListFeeds(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(feeds))
	for _, f := range feeds {
		e := recFeed{ID: f.ID, Title: f.Name(), Domain: hostOf(firstNonEmpty(f.SiteURL, f.URL)), Kind: f.Kind, Paused: f.Paused,
			Posts: f.Total, Unread: f.Unread, CreatedAt: f.CreatedAt, URL: f.URL}
		if f.FolderID != nil {
			e.Folder = folders[*f.FolderID]
		}
		out[strconv.FormatInt(f.ID, 10)] = e
	}
	return out, nil
}

// hostOf is a web address's host without "www." ("" when it has none).
func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}
