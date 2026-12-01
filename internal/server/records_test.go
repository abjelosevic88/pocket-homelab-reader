package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-reader/internal/config"
	"github.com/abjelosevic88/pocket-homelab-reader/internal/store"
)

// recordsLinks starts Reader behind a fake Core whose pcx_<who>_<records|export>
// tokens are links from Pocket Insights acting for alice@ or bob@.
func recordsLinks(t *testing.T) *app {
	t.Helper()
	coreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/auth/introspect" {
			io.WriteString(w, `{}`)
			return
		}
		var in struct {
			Token string `json:"token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		parts := strings.SplitN(strings.TrimPrefix(in.Token, "pcx_"), "_", 2)
		if len(parts) != 2 {
			io.WriteString(w, `{"active":false}`)
			return
		}
		scope := map[string]string{"records": core.ScopeRecords, "export": core.ScopeMoveExport}[parts[1]]
		email := parts[0] + "@example.com"
		fmt.Fprintf(w, `{"active":true,"kind":"delegated","scope":%q,"audience":"reader","user":{"id":1,"sub":%q,"email":%q,"name":%q,"role":"member"},"app":{"id":9,"slug":"insights","name":"Pocket Insights"}}`, scope, email, email, parts[0])
	}))
	t.Cleanup(coreSrv.Close)
	return newApp(t, func(c *config.Config) { c.CoreURL = coreSrv.URL })
}

func TestRecordsContract(t *testing.T) {
	a := recordsLinks(t)
	ctx := context.Background()
	alice, bob := a.ids["Alice"], a.ids["Bob"]
	if err := a.s.seedDemo(ctx, alice); err != nil {
		t.Fatal(err)
	}
	// Alice's private bits: a note on an article, an AI summary, a link with a token
	page, _, err := a.st.SavePage(ctx, alice, &store.Article{URL: "https://news.example/story?token=SECRETTOKEN42", Title: "A story with a token link",
		SiteName: "News", Content: "<p>PRIVATEBODYTEXT of the story.</p>", Excerpt: "PRIVATEEXCERPT", Tags: "news", ExtractState: "done", SavedAt: store.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.st.DB.Exec(`UPDATE articles SET note = 'MYPRIVATENOTE', ai_summary = 'MYAISUMMARY' WHERE id = ?`, page.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.st.CreateHighlight(ctx, alice, &store.Highlight{ArticleID: page.ID, Text: "HIGHLIGHTEDTEXT", Note: "HIGHLIGHTNOTE", Prefix: "PREFIXTEXT", Suffix: "SUFFIXTEXT", Color: "yellow"}); err != nil {
		t.Fatal(err)
	}
	// Bob's reading
	bp, _, err := a.st.SavePage(ctx, bob, &store.Article{URL: "https://bob.example/only-bob", Title: "BOBSONLYPAGE", SiteName: "Bob", Content: "<p>bob</p>", SavedAt: store.Now()})
	if err != nil {
		t.Fatal(err)
	}
	_ = a.st.CreateHighlight(ctx, bob, &store.Highlight{ArticleID: bp.ID, Text: "bob's passage", Color: "blue"})

	for _, tok := range []string{a.alice, "pcx_alice_records"} {
		code, body := a.raw(tok, "GET", core.RecordsPath, "", nil)
		if code != 200 {
			t.Fatalf("%s: %d %s", tok, code, body)
		}
		var out struct {
			Format   string         `json:"format"`
			Filtered bool           `json:"filtered"`
			Meta     map[string]any `json:"meta"`
			Changes  []struct {
				Kind   string         `json:"kind"`
				ID     string         `json:"id"`
				Record map[string]any `json:"record"`
			} `json:"changes"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		if out.Format != "pocket-records/1" || out.Meta["schema_version"] != "1" || !out.Filtered || out.Meta["app"] != "pocket-reader" {
			t.Fatalf("answer: %s", body[:min(len(body), 400)])
		}
		present, counts := map[string]map[string]bool{}, map[string]int{}
		for _, c := range out.Changes {
			counts[c.Kind]++
			if present[c.Kind] == nil {
				present[c.Kind] = map[string]bool{}
			}
			for _, p := range core.RecordPaths(c.Record) {
				present[c.Kind][p] = true
			}
		}
		for kind, fields := range recordFields {
			for _, f := range fields {
				if !present[kind][f] {
					t.Errorf("%s.%s is listed but in no record", kind, f)
				}
			}
		}
		// every saved page and read, starred or highlighted post; no unread post
		var engaged int
		_ = a.st.DB.QueryRow(`SELECT COUNT(1) FROM articles a WHERE user_id = ? AND (saved = 1 OR read = 1 OR starred = 1 OR EXISTS (SELECT 1 FROM highlights h WHERE h.article_id = a.id))`, alice).Scan(&engaged)
		if counts["article"] != engaged || counts["feed"] != len(demoFeeds) || counts["highlight"] < 5 {
			t.Fatalf("counts %v (engaged %d)", counts, engaged)
		}
		var found bool
		for _, c := range out.Changes {
			if c.Kind == "article" && c.ID == fmt.Sprint(page.ID) {
				found = c.Record["domain"] == "news.example" && c.Record["status"] == "unread" && c.Record["kind"] == "page" && c.Record["highlights"] == float64(1)
			}
		}
		if !found {
			t.Error("the saved page is not listed as it should be")
		}
		for _, secret := range []string{"BOBSONLYPAGE", "bob.example", "bob's passage", "SECRETTOKEN42", "token=", "PRIVATEBODYTEXT", "PRIVATEEXCERPT",
			"MYPRIVATENOTE", "MYAISUMMARY", "HIGHLIGHTEDTEXT", "HIGHLIGHTNOTE", "PREFIXTEXT", "SUFFIXTEXT",
			"Try this next weekend.", "Salt early, taste often", "/feed.xml", "/posts/", `"url"`, `"excerpt"`, `"note"`, `"content"`, `"text"`} {
			if bytes.Contains(body, []byte(secret)) {
				t.Errorf("%q leaked into the records answer", secret)
			}
		}
	}

	// pocket:records reaches the route and nothing else; move:export does not reach it
	for _, c := range []struct {
		tok, method, path string
		want              int
	}{
		{"pcx_alice_records", "GET", core.RecordsPath, 200},
		{"pcx_alice_records", "GET", "/api/v1/export.json", 403},
		{"pcx_alice_records", "GET", "/api/v1/export.csv", 403},
		{"pcx_alice_records", "GET", core.PortablePath, 403},
		{"pcx_alice_records", "GET", "/api/v1/articles", 403},
		{"pcx_alice_records", "GET", "/api/v1/highlights", 403},
		{"pcx_alice_export", "GET", core.RecordsPath, 403},
		{"pcx_alice_export", "GET", "/api/v1/export.json", 200},
	} {
		if code, body := a.raw(c.tok, c.method, c.path, "", nil); code != c.want {
			t.Errorf("%s %s %s → %d, want %d (%.200s)", c.tok, c.method, c.path, code, c.want, body)
		}
	}
	// it only reads (the router has no other method there)
	if code, _ := a.raw("pcx_alice_records", "POST", core.RecordsPath, "application/json", []byte("{}")); code < 400 {
		t.Errorf("POST records → %d", code)
	}
	// a link as Bob sees only Bob's
	_, body := a.raw("pcx_bob_records", "GET", core.RecordsPath, "", nil)
	if !bytes.Contains(body, []byte("BOBSONLYPAGE")) || bytes.Contains(body, []byte("Slow Kitchen")) {
		t.Errorf("bob's answer: %.300s", body)
	}
}

// TestRecordsFixture writes the route's answer over the demo data to
// $READER_RECORDS_FIXTURE (the fixture Pocket Insights tests against).
func TestRecordsFixture(t *testing.T) {
	path := os.Getenv("READER_RECORDS_FIXTURE")
	if path == "" {
		t.Skip("READER_RECORDS_FIXTURE not set")
	}
	a := newApp(t, nil)
	if err := a.s.seedDemo(context.Background(), a.ids["Alice"]); err != nil {
		t.Fatal(err)
	}
	code, body := a.raw(a.alice, "GET", core.RecordsPath, "", nil)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var v any
	_ = json.Unmarshal(body, &v)
	out, _ := json.MarshalIndent(v, "", " ")
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
