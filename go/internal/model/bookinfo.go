package model

// BookInfo is the read-only WeRead catalog detail used by the book detail
// page. Notes stay in their own caches; this type only describes the book.
type BookInfo struct {
	BookID      string  `json:"book_id"`
	Title       string  `json:"title,omitempty"`
	Author      string  `json:"author,omitempty"`
	Translator  string  `json:"translator,omitempty"`
	Intro       string  `json:"intro,omitempty"`
	Category    string  `json:"category,omitempty"`
	Publisher   string  `json:"publisher,omitempty"`
	PublishTime string  `json:"publish_time,omitempty"`
	ISBN        string  `json:"isbn,omitempty"`
	WordCount   int     `json:"word_count,omitempty"`
	Rating      float64 `json:"rating,omitempty"`
	RatingCount int     `json:"rating_count,omitempty"`
	FetchedAt   int64   `json:"fetched_at,omitempty"`
}
