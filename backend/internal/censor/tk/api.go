package tk

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/doclist"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// Me is who the token reads as (GET /api/v1/me).
type Me struct {
	UserID      string  `json:"user_id"`
	DisplayName string  `json:"display_name"`
	FirstName   string  `json:"first_name"`
	LastName    string  `json:"last_name"`
	Role        string  `json:"role"`
	Language    *string `json:"language"`
}

// Me reads the token's own profile: the censor reports whose view of TK it measured.
func (c *Client) Me(ctx context.Context) (Me, error) {
	var me Me
	err := c.get(ctx, "/api/v1/me", nil, &me)
	return me, err
}

// Documents reads the whole list of documents the token may see, page by page (GET
// /api/v1/documents, oldest first). It fails rather than return part of the list: a page whose
// total disagrees with the first, or a list that ends short of it, means the corpus changed
// while it was read.
func (c *Client) Documents(ctx context.Context) ([]doclist.Document, error) {
	var all []doclist.Document
	query := url.Values{"limit": {strconv.Itoa(doclist.MaxLimit)}, "sort": {"created"}, "order": {"asc"}}
	total := -1
	for {
		var page doclist.Page
		if err := c.get(ctx, "/api/v1/documents", query, &page); err != nil {
			return nil, err
		}
		if total < 0 {
			total = page.Total
		} else if page.Total != total {
			return nil, fmt.Errorf("the document count changed from %d to %d while reading; read again", total, page.Total)
		}
		all = append(all, page.Documents...)
		if page.NextCursor == "" {
			break
		}
		query.Set("after", page.NextCursor)
	}
	if len(all) != total {
		return nil, fmt.Errorf("read %d documents, TK counts %d; read again", len(all), total)
	}
	return all, nil
}

// Document reads one document with its text and chunks (GET /api/v1/documents/{id}). An
// unknown document and one the token may not see are the same 404 (IsNotFound).
func (c *Client) Document(ctx context.Context, id string) (doclist.Detail, error) {
	var d doclist.Detail
	err := c.get(ctx, "/api/v1/documents/"+url.PathEscape(id), nil, &d)
	return d, err
}

// SearchAnswer is the answer of POST /api/v1/search.
type SearchAnswer struct {
	Count     int             `json:"count"`
	Results   []search.Result `json:"results"`
	Truncated bool            `json:"truncated"`
}

// Search runs one query as a person would, with no filter, and returns how long TK took to
// answer. It is marked as an evaluation: TK answers it like any other search but keeps it out
// of the search history, the term statistics and the quality log, so a measurement does not
// show up as a knowledge gap.
func (c *Client) Search(ctx context.Context, query string, limit int) (SearchAnswer, time.Duration, error) {
	var a SearchAnswer
	took, err := c.post(ctx, "/api/v1/search", map[string]any{"query": query, "limit": limit, "evaluation": true}, &a)
	return a, took, err
}

// Version is the commit the instance runs (GET /api/v1/version), "unknown" for a build that
// was not told.
func (c *Client) Version(ctx context.Context) (string, error) {
	info, err := c.Info(ctx)
	return info.Version, err
}

// ServerInfo is the answer of GET /api/v1/version: the commit, and how the instance ranks.
// Search is nil for an instance from before it reported that.
type ServerInfo struct {
	Version string           `json:"version"`
	Search  *search.Settings `json:"search,omitempty"`
}

// Info reads the commit the instance runs and its search settings (vector cutoff, reranking on
// or off), so a measurement records how the results it measured were ranked.
func (c *Client) Info(ctx context.Context) (ServerInfo, error) {
	var v ServerInfo
	err := c.get(ctx, "/api/v1/version", nil, &v)
	return v, err
}
