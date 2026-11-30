package rlstest

import (
	"log/slog"
	"slices"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/doclist"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// filterFixture is one document per filter case, all in one department and
// all carrying the same search word, so both the list and the search can be
// asked about exactly these documents.
type filterFixture struct {
	dept                                                     string
	current, pending, expiring, later, expired, invalid, att string
}

func newFilterFixture(t *testing.T, owner string) filterFixture {
	t.Helper()
	dept := newDepartment(t, "docfilter-"+randSuffix(), "approved", "")
	f := filterFixture{
		dept:     dept,
		current:  newDocument(t, "Aktuell", owner, true, dept),
		pending:  newDocument(t, "Entwurf", owner, false, dept),
		expiring: newDocument(t, "Läuft bald ab", owner, true, dept),
		later:    newDocument(t, "Läuft später ab", owner, true, dept),
		expired:  newDocument(t, "Abgelaufen", owner, true, dept),
		invalid:  newDocument(t, "Ungültig gesetzt", owner, true, dept),
		att:      newDocument(t, "Mit Anhang", owner, true, dept),
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := adminDB.Pool().Exec(ctx(), sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`update public.documents set valid_until = now() + interval '10 days' where id = $1::uuid`, f.expiring)
	exec(`update public.documents set valid_until = now() + interval '60 days' where id = $1::uuid`, f.later)
	exec(`update public.documents set valid_until = now() - interval '1 day' where id = $1::uuid`, f.expired)
	exec(`update public.documents set valid = false where id = $1::uuid`, f.invalid)
	exec(`insert into public.document_attachments (document_id, filename, storage_path, size_bytes)
	      values ($1::uuid, 'plan.pdf', 'attachments/plan.pdf', 10)`, f.att)
	for _, id := range f.all() {
		exec(`insert into public.document_chunks (document_id, chunk_index, content) values ($1::uuid, 0, 'filterwort')`, id)
	}
	return f
}

func (f filterFixture) all() []string {
	return []string{f.current, f.pending, f.expiring, f.later, f.expired, f.invalid, f.att}
}

func sorted(ids []string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

// TestDocFilter: the list and the search filter by approval, validity
// and attachments with the one docfilter definition — the list shows exactly
// the documents in each class, and the search returns exactly those of them it
// can return at all (never an invalidated one), so a count from the list
// matches what a filtered search or list shows. Filters combine with the
// department scope and any sort order.
func TestDocFilter(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	f := newFilterFixture(t, admin)
	svc := search.New(testDB, stubEmbeddingServer(t), slog.Default(), 4, 50)

	cases := []struct {
		name   string
		filter docfilter.Filter
		list   []string
		search []string
	}{
		{"no filter", docfilter.Filter{}, f.all(),
			[]string{f.current, f.pending, f.expiring, f.later, f.expired, f.att}},
		{"approved", docfilter.Filter{Status: docfilter.StatusApproved},
			[]string{f.current, f.expiring, f.later, f.expired, f.invalid, f.att},
			[]string{f.current, f.expiring, f.later, f.expired, f.att}},
		{"pending", docfilter.Filter{Status: docfilter.StatusPending}, []string{f.pending}, []string{f.pending}},
		{"current", docfilter.Filter{Validity: docfilter.ValidityCurrent},
			[]string{f.current, f.pending, f.expiring, f.later, f.att},
			[]string{f.current, f.pending, f.expiring, f.later, f.att}},
		{"expiring within 30 days", docfilter.Filter{Validity: docfilter.ValidityExpiring},
			[]string{f.expiring}, []string{f.expiring}},
		{"expired", docfilter.Filter{Validity: docfilter.ValidityExpired}, []string{f.expired}, []string{f.expired}},
		{"invalidated by hand", docfilter.Filter{Validity: docfilter.ValidityInvalid}, []string{f.invalid}, nil},
		{"lapsed: expired or invalidated", docfilter.Filter{Validity: docfilter.ValidityLapsed}, []string{f.expired, f.invalid}, []string{f.expired}},
		{"with attachments", docfilter.Filter{Attachments: docfilter.AttachmentsWith}, []string{f.att}, []string{f.att}},
		{"without attachments", docfilter.Filter{Attachments: docfilter.AttachmentsWithout},
			[]string{f.current, f.pending, f.expiring, f.later, f.expired, f.invalid},
			[]string{f.current, f.pending, f.expiring, f.later, f.expired}},
		{"combined", docfilter.Filter{Status: docfilter.StatusApproved, Validity: docfilter.ValidityCurrent, Attachments: docfilter.AttachmentsWithout},
			[]string{f.current, f.expiring, f.later}, []string{f.current, f.expiring, f.later}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			page, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{
				Departments: []string{f.dept}, Filter: c.filter, Sort: doclist.SortTitle, Order: doclist.OrderDesc,
			})
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			var listed []string
			for _, d := range page.Documents {
				listed = append(listed, d.DocumentID)
			}
			if !slices.Equal(sorted(listed), sorted(c.list)) || page.Total != len(c.list) {
				t.Errorf("list = %v (total %d), want %v", listed, page.Total, c.list)
			}

			results, _, err := svc.Search(ctx(), claims(admin), "search", "filterwort", 50, []string{f.dept}, nil, c.filter)
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			var found []string
			for _, r := range results {
				if !slices.Contains(found, r.DocumentID) {
					found = append(found, r.DocumentID)
				}
			}
			if !slices.Equal(sorted(found), sorted(c.search)) {
				t.Errorf("search = %v, want %v", found, c.search)
			}
		})
	}

	t.Run("a filter pages like the unfiltered list", func(t *testing.T) {
		filter := docfilter.Filter{Status: docfilter.StatusApproved}
		var seen []string
		after := ""
		for {
			page, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{
				Departments: []string{f.dept}, Filter: filter, Sort: doclist.SortTitle, Limit: 2, After: after,
			})
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			for _, d := range page.Documents {
				seen = append(seen, d.DocumentID)
			}
			if page.NextCursor == "" {
				break
			}
			after = page.NextCursor
		}
		if len(seen) != 6 {
			t.Errorf("paged through %d approved documents, want 6", len(seen))
		}
	})
}
