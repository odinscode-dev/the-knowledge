package rlstest

import (
	"encoding/base64"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/doclist"
)

// TestDocListSort: the list can be ordered by creation date, change date or
// title, each both ways, and paging through any of these orders serves every
// document exactly once whatever the page size.
func TestDocListSort(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	dept := newDepartment(t, "doclist-sort", "approved", "")

	// Created in this order. The titles are chosen so that dictionary order
	// differs from byte order: an umlaut and lower case would sort after every
	// capital under a plain byte comparison.
	created := []string{"Zucker", "apfelmus", "Öl", "Birne", "Äpfel", "zebra"}
	ids := map[string]string{}
	for _, title := range created {
		ids[title] = newDocument(t, title, admin, true, dept)
	}

	// Last changes, deliberately in yet another order; "Birne" never changed,
	// so its creation time counts.
	base := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	changes := map[string]time.Duration{
		"Öl": 1 * time.Hour, "zebra": 2 * time.Hour, "Zucker": 3 * time.Hour,
		"Äpfel": 4 * time.Hour, "apfelmus": 5 * time.Hour,
	}
	for title, offset := range changes {
		if _, err := adminDB.Pool().Exec(ctx(),
			`update public.documents set changed_at = $1 where id = $2::uuid`,
			base.Add(offset), ids[title]); err != nil {
			t.Fatalf("set changed_at: %v", err)
		}
	}

	byTitle := []string{"Äpfel", "apfelmus", "Birne", "Öl", "zebra", "Zucker"}
	byChange := []string{"Birne", "Öl", "zebra", "Zucker", "Äpfel", "apfelmus"}
	reversed := func(s []string) []string {
		r := slices.Clone(s)
		slices.Reverse(r)
		return r
	}

	cases := []struct {
		sort  doclist.Sort
		order doclist.Order
		want  []string
	}{
		{"", "", created},
		{doclist.SortCreated, doclist.OrderDesc, reversed(created)},
		{doclist.SortUpdated, doclist.OrderAsc, byChange},
		{doclist.SortUpdated, doclist.OrderDesc, reversed(byChange)},
		{doclist.SortTitle, doclist.OrderAsc, byTitle},
		{doclist.SortTitle, doclist.OrderDesc, reversed(byTitle)},
	}
	for _, c := range cases {
		for _, limit := range []int{1, 2, 4, 50} {
			got, total := listAll(t, admin, doclist.Query{
				Departments: []string{dept}, Sort: c.sort, Order: c.order, Limit: limit,
			})
			if !slices.Equal(got, c.want) || total != len(created) {
				t.Errorf("sort %q %q, limit %d: got %v (total %d), want %v", c.sort, c.order, limit, got, total, c.want)
			}
		}
	}

	// A cursor belongs to the order it was issued for.
	first, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{
		Departments: []string{dept}, Sort: doclist.SortTitle, Limit: 2,
	})
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	for _, other := range []doclist.Query{
		{Departments: []string{dept}, After: first.NextCursor},
		{Departments: []string{dept}, Sort: doclist.SortTitle, Order: doclist.OrderDesc, After: first.NextCursor},
	} {
		if _, err := doclist.List(ctx(), testDB, claims(admin), other); !errors.Is(err, doclist.ErrInvalidCursor) {
			t.Errorf("cursor reused for sort %q %q: err = %v, want ErrInvalidCursor", other.Sort, other.Order, err)
		}
	}

	// A cursor from before (creation time and id only) still continues the
	// default order.
	oldest, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Departments: []string{dept}, Limit: 1})
	if err != nil {
		t.Fatalf("oldest: %v", err)
	}
	legacy := base64.RawURLEncoding.EncodeToString([]byte(
		`{"t":"` + oldest.Documents[0].CreatedAt.Format(time.RFC3339Nano) + `","i":"` + oldest.Documents[0].DocumentID + `"}`))
	rest, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Departments: []string{dept}, After: legacy})
	if err != nil {
		t.Fatalf("legacy cursor: %v", err)
	}
	var restTitles []string
	for _, d := range rest.Documents {
		restTitles = append(restTitles, d.Title)
	}
	if !slices.Equal(restTitles, created[1:]) {
		t.Errorf("legacy cursor: got %v, want %v", restTitles, created[1:])
	}

	// Unknown sort keys and directions are named, not ignored.
	if _, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Sort: "size"}); !errors.Is(err, doclist.ErrInvalidSort) {
		t.Errorf("sort size: err = %v, want ErrInvalidSort", err)
	}
	if _, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Order: "up"}); !errors.Is(err, doclist.ErrInvalidOrder) {
		t.Errorf("order up: err = %v, want ErrInvalidOrder", err)
	}
}
