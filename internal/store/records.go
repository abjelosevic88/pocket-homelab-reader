package store

import "context"

// What Pocket Insights may read (pocket:records): the articles a person
// kept or read and their highlights' places, never any text.

// ListEngaged returns every article of a person they saved, read, starred
// or highlighted (unread feed posts are left out), without content.
func (s *Store) ListEngaged(ctx context.Context, uid int64) ([]Article, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+articleCols+articleFrom+`WHERE a.user_id = ?
		AND (a.saved = 1 OR a.read = 1 OR a.starred = 1 OR EXISTS (SELECT 1 FROM highlights h WHERE h.article_id = a.id))
		ORDER BY a.id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Article{}
	for rows.Next() {
		a, err := scanArticle(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// HighlightMark is where and when a passage was marked, without its text or note.
type HighlightMark struct {
	ID        int64   `json:"id"`
	ArticleID int64   `json:"article_id"`
	Color     string  `json:"color"`
	Position  float64 `json:"position"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

// ListHighlightMarks returns every highlight of a person, without text or note.
func (s *Store) ListHighlightMarks(ctx context.Context, uid int64) ([]HighlightMark, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, article_id, color, position, created_at, updated_at
		FROM highlights WHERE user_id = ? ORDER BY id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HighlightMark{}
	for rows.Next() {
		var h HighlightMark
		if err := rows.Scan(&h.ID, &h.ArticleID, &h.Color, &h.Position, &h.CreatedAt, &h.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
