package rlstest

import (
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/doclist"
	"github.com/odinscode-dev/the-knowledge/internal/docvalidity"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

func validityService(t *testing.T) *ingest.Service {
	t.Helper()
	return ingest.New(testDB, fakeEmbedder(t), nil, nil, nil, slog.Default(), 1000, 100, 800)
}

func setUntil(t *testing.T, docID string, until *time.Time) {
	t.Helper()
	if _, err := adminDB.Pool().Exec(ctx(), `update public.documents set valid_until = $2 where id = $1::uuid`, docID, until); err != nil {
		t.Fatal(err)
	}
}

func validityOf(t *testing.T, docID string) docvalidity.State {
	t.Helper()
	var s docvalidity.State
	if err := adminDB.Pool().QueryRow(ctx(),
		`select valid, valid_from, valid_until from public.documents where id = $1::uuid`, docID,
	).Scan(&s.Valid, &s.From, &s.Until); err != nil {
		t.Fatal(err)
	}
	return s
}

type validityAudit struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
	Before struct {
		Valid      bool    `json:"valid"`
		ValidUntil *string `json:"valid_until"`
	} `json:"before"`
	After struct {
		Valid      bool    `json:"valid"`
		ValidUntil *string `json:"valid_until"`
	} `json:"after"`
}

func validityAudits(t *testing.T, docID string) []validityAudit {
	t.Helper()
	rows, err := adminDB.Pool().Query(ctx(),
		`select detail from audit.event where target_id = $1::uuid and action = 'set_validity' order by occurred_at`, docID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []validityAudit
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var a validityAudit
		if err := json.Unmarshal(raw, &a); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

func listedIDs(t *testing.T, admin, dept string, filter docfilter.Filter) []string {
	t.Helper()
	page, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Departments: []string{dept}, Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, d := range page.Documents {
		ids = append(ids, d.DocumentID)
	}
	return ids
}

// TestSetValidity: the creator and admin/supervisor change a
// document's validity, nobody else, the result is checked and audited, and the
// document filters see it at once.
func TestSetValidity(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	owner := newUser(t, "user1")
	other := newUser(t, "user2")
	svc := validityService(t)
	dept := newDepartment(t, "validity-"+randSuffix(), "approved", "")
	// A group that sees the department: the creator and another reader are in it.
	group := newGroup(t, "validity-"+randSuffix())
	addMember(t, owner, group)
	addMember(t, other, group)
	attachGroup(t, dept, group)
	yes, no := true, false
	day := 24 * time.Hour
	in := func(d time.Duration) time.Time { return time.Now().Add(d).UTC().Truncate(time.Second) }

	t.Run("renewing moves a document out of the expiring list", func(t *testing.T) {
		doc := newDocument(t, "Läuft ab", owner, true, dept)
		soon := in(10 * day)
		setUntil(t, doc, &soon)
		if !slices.Contains(listedIDs(t, admin, dept, docfilter.Filter{Validity: docfilter.ValidityExpiring}), doc) {
			t.Fatal("the document should be expiring before the renewal")
		}

		next := in(400 * day)
		res, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{Until: docvalidity.At(next), Reason: "geprüft"})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Changed || res.Expired || !res.Valid || res.Until == nil || !res.Until.Equal(next) {
			t.Fatalf("result = %+v", res)
		}
		if got := validityOf(t, doc); got.Until == nil || !got.Until.Equal(next) {
			t.Fatalf("stored = %+v", got)
		}
		if slices.Contains(listedIDs(t, admin, dept, docfilter.Filter{Validity: docfilter.ValidityExpiring}), doc) {
			t.Error("a renewed document is no longer expiring")
		}
		if !slices.Contains(listedIDs(t, admin, dept, docfilter.Filter{Validity: docfilter.ValidityCurrent}), doc) {
			t.Error("a renewed document is current")
		}

		audits := validityAudits(t, doc)
		if len(audits) != 1 {
			t.Fatalf("want one audit row, got %d", len(audits))
		}
		a := audits[0]
		if a.Title != "Läuft ab" {
			t.Errorf("the audit row names the document: %q", a.Title)
		}
		if a.Reason != "geprüft" || a.Before.ValidUntil == nil || a.After.ValidUntil == nil ||
			*a.After.ValidUntil != next.Format(time.RFC3339) || *a.Before.ValidUntil != soon.Format(time.RFC3339) {
			t.Errorf("audit = %+v", a)
		}
	})

	t.Run("an expired document comes back with a new date", func(t *testing.T) {
		doc := newDocument(t, "Abgelaufen", owner, true, dept)
		past := in(-5 * day)
		setUntil(t, doc, &past)
		if !slices.Contains(listedIDs(t, admin, dept, docfilter.Filter{Validity: docfilter.ValidityExpired}), doc) {
			t.Fatal("the document should be expired before the renewal")
		}
		if _, err := svc.SetValidity(ctx(), claims(admin), doc, docvalidity.Change{Until: docvalidity.At(in(90 * day))}); err != nil {
			t.Fatal(err)
		}
		if slices.Contains(listedIDs(t, admin, dept, docfilter.Filter{Validity: docfilter.ValidityExpired}), doc) {
			t.Error("a renewed document is no longer expired")
		}
	})

	t.Run("invalidate and reinstate keep the dates", func(t *testing.T) {
		doc := newDocument(t, "Wird ungültig", owner, true, dept)
		until := in(200 * day)
		setUntil(t, doc, &until)

		res, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{Valid: &no, Reason: "ersetzt durch neues Dokument"})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Changed || res.Valid || res.Until == nil || !res.Until.Equal(until) {
			t.Fatalf("result = %+v", res)
		}
		if !slices.Contains(listedIDs(t, admin, dept, docfilter.Filter{Validity: docfilter.ValidityInvalid}), doc) {
			t.Error("an invalidated document is listed as invalid")
		}
		if slices.Contains(listedIDs(t, admin, dept, docfilter.Filter{Validity: docfilter.ValidityCurrent}), doc) {
			t.Error("an invalidated document is not current")
		}

		if _, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{Valid: &yes}); err != nil {
			t.Fatal(err)
		}
		if got := validityOf(t, doc); !got.Valid || got.Until == nil || !got.Until.Equal(until) {
			t.Fatalf("stored = %+v", got)
		}
		if !slices.Contains(listedIDs(t, admin, dept, docfilter.Filter{Validity: docfilter.ValidityCurrent}), doc) {
			t.Error("a reinstated document is current again")
		}
		if n := len(validityAudits(t, doc)); n != 2 {
			t.Errorf("want two audit rows, got %d", n)
		}
	})

	t.Run("a date can be removed", func(t *testing.T) {
		doc := newDocument(t, "Unbefristet", owner, true, dept)
		until := in(30 * day)
		setUntil(t, doc, &until)
		res, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{Until: docvalidity.Clear()})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Changed || res.Until != nil || validityOf(t, doc).Until != nil {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("only the creator and admin or supervisor may change it", func(t *testing.T) {
		doc := newDocument(t, "Fremd", owner, true, dept)
		_, err := svc.SetValidity(ctx(), claims(other), doc, docvalidity.Change{Valid: &no})
		if !errors.Is(err, ingest.ErrNotOwner) {
			t.Fatalf("a reader who is not the creator: err = %v, want ErrNotOwner", err)
		}
		if !validityOf(t, doc).Valid {
			t.Error("nothing may have changed")
		}
		if n := len(validityAudits(t, doc)); n != 0 {
			t.Errorf("a refused change leaves no audit row, got %d", n)
		}

		supervisor := newUser(t, "supervisor")
		if _, err := svc.SetValidity(ctx(), claims(supervisor), doc, docvalidity.Change{Valid: &no}); err != nil {
			t.Fatalf("supervisor: %v", err)
		}
	})

	t.Run("a document the caller cannot see is not found", func(t *testing.T) {
		draft := newDocument(t, "Entwurf", owner, false, dept)
		_, err := svc.SetValidity(ctx(), claims(other), draft, docvalidity.Change{Valid: &no})
		if !errors.Is(err, ingest.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
		_, err = svc.SetValidity(ctx(), claims(admin), "00000000-0000-0000-0000-000000000000", docvalidity.Change{Valid: &no})
		if !errors.Is(err, ingest.ErrNotFound) {
			t.Fatalf("unknown id: err = %v, want ErrNotFound", err)
		}
	})

	t.Run("the window must stay in order", func(t *testing.T) {
		doc := newDocument(t, "Fenster", owner, true, dept)
		from, until := in(10*day), in(20*day)
		if _, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{From: docvalidity.At(from), Until: docvalidity.At(until)}); err != nil {
			t.Fatal(err)
		}
		before := validityOf(t, doc)

		bad := []docvalidity.Change{
			{Until: docvalidity.At(in(5 * day))},                                      // ends before the stored start
			{From: docvalidity.At(in(30 * day))},                                      // starts after the stored end
			{Until: docvalidity.At(from)},                                             // ends the instant it starts
			{From: docvalidity.At(in(50 * day)), Until: docvalidity.At(in(40 * day))}, // both given, inverted
		}
		for i, c := range bad {
			if _, err := svc.SetValidity(ctx(), claims(owner), doc, c); !errors.Is(err, docvalidity.ErrRange) {
				t.Errorf("case %d: err = %v, want ErrRange", i, err)
			}
		}
		if got := validityOf(t, doc); !got.Same(before) {
			t.Errorf("a refused change must store nothing: %+v -> %+v", before, got)
		}

		if _, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{From: docvalidity.Clear(), Until: docvalidity.At(in(5 * day))}); err != nil {
			t.Fatalf("dropping the start makes an earlier end fine: %v", err)
		}
	})

	t.Run("a past end date expires the document at once", func(t *testing.T) {
		doc := newDocument(t, "Sofort ab", owner, true, dept)
		res, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{Until: docvalidity.At(in(-1 * time.Hour))})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Expired || !res.Valid {
			t.Fatalf("result = %+v", res)
		}
		if !slices.Contains(listedIDs(t, admin, dept, docfilter.Filter{Validity: docfilter.ValidityExpired}), doc) {
			t.Error("the document is expired")
		}
	})

	t.Run("a request that changes nothing writes nothing", func(t *testing.T) {
		doc := newDocument(t, "Gleich", owner, true, dept)
		res, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{Valid: &yes})
		if err != nil {
			t.Fatal(err)
		}
		if res.Changed || !res.Valid {
			t.Fatalf("result = %+v", res)
		}
		if n := len(validityAudits(t, doc)); n != 0 {
			t.Errorf("no audit row for no change, got %d", n)
		}
	})

	t.Run("validity is not an edit", func(t *testing.T) {
		doc := newDocument(t, "Kein Edit", owner, true, dept)
		if _, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{Valid: &no}); err != nil {
			t.Fatal(err)
		}
		var editedAt *time.Time
		var editedBy *string
		if err := adminDB.Pool().QueryRow(ctx(),
			`select changed_at, changed_by_name from public.documents where id = $1::uuid`, doc,
		).Scan(&editedAt, &editedBy); err != nil {
			t.Fatal(err)
		}
		if editedAt != nil || editedBy != nil {
			t.Errorf("changed_at/changed_by_name must stay as they were: %v %v", editedAt, editedBy)
		}
		if v := versionNumbers(t, doc); len(v) != 0 {
			t.Errorf("no version for a validity change, got %v", v)
		}
	})

	t.Run("an empty change or a long reason is refused before the database", func(t *testing.T) {
		doc := newDocument(t, "Leer", owner, true, dept)
		if _, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{}); !errors.Is(err, docvalidity.ErrEmptyChange) {
			t.Errorf("empty: %v", err)
		}
		long := make([]byte, docvalidity.MaxReasonRunes+1)
		for i := range long {
			long[i] = 'x'
		}
		if _, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{Valid: &no, Reason: string(long)}); !errors.Is(err, docvalidity.ErrReasonTooLong) {
			t.Errorf("long reason: %v", err)
		}
	})
}

// TestIngestRejectsInvertedWindow: a document cannot be created with a window
// that ends before it begins.
func TestIngestRejectsInvertedWindow(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "admin")
	svc := validityService(t)
	from := time.Now().Add(48 * time.Hour)
	until := time.Now().Add(24 * time.Hour)
	_, err := svc.Ingest(ctx(), claims(owner), ingest.Meta{
		Title: "Falsch herum", ValidFrom: &from, ValidUntil: &until, Departments: []string{"public"},
	}, "text", nil, nil)
	if !errors.Is(err, docvalidity.ErrRange) {
		t.Fatalf("err = %v, want ErrRange", err)
	}
}

// TestInvalidationRecord: marking a document invalid records when,
// by whom and why on the document itself, reinstating clears it, and a change
// of dates alone leaves the record. The list shows it to everyone who may list
// the document — no new visibility rule, only the search ever hid these.
func TestInvalidationRecord(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	owner := newUser(t, "user1")
	reader := newUser(t, "user2")
	svc := validityService(t)
	dept := newDepartment(t, "lapsed-"+randSuffix(), "approved", "")
	group := newGroup(t, "lapsed-"+randSuffix())
	addMember(t, owner, group)
	addMember(t, reader, group)
	attachGroup(t, dept, group)
	yes, no := true, false

	rowOf := func(t *testing.T, as, doc string) doclist.Document {
		t.Helper()
		page, err := doclist.List(ctx(), testDB, claims(as), doclist.Query{Departments: []string{dept}, Filter: docfilter.Filter{Validity: docfilter.ValidityLapsed}})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range page.Documents {
			if d.DocumentID == doc {
				return d
			}
		}
		t.Fatalf("document %s is not in the lapsed list of %s", doc, as)
		return doclist.Document{}
	}

	doc := newDocument(t, "Wird ungültig", owner, true, dept)
	if _, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{Valid: &no, Reason: "ersetzt durch Neu"}); err != nil {
		t.Fatal(err)
	}

	for _, as := range []string{owner, reader, admin} {
		d := rowOf(t, as, doc)
		if d.Valid || d.InvalidatedAt == nil || d.InvalidatedByName == nil || *d.InvalidatedByName != "user1" ||
			d.InvalidatedReason == nil || *d.InvalidatedReason != "ersetzt durch Neu" {
			t.Errorf("as %s: row = %+v", as, d)
		}
		if time.Since(*d.InvalidatedAt) > time.Minute {
			t.Errorf("invalidated_at = %v, want now", d.InvalidatedAt)
		}
	}
	got, err := doclist.Get(ctx(), testDB, claims(reader), doc)
	if err != nil {
		t.Fatal(err)
	}
	if got.InvalidatedReason == nil || *got.InvalidatedReason != "ersetzt durch Neu" {
		t.Errorf("the document page reads the same record: %+v", got.Document)
	}

	// A change of dates alone leaves who, when and why.
	first := *got.InvalidatedAt
	until := time.Now().Add(100 * 24 * time.Hour).UTC().Truncate(time.Second)
	if _, err := svc.SetValidity(ctx(), claims(admin), doc, docvalidity.Change{Until: docvalidity.At(until), Reason: "Datum nachgetragen"}); err != nil {
		t.Fatal(err)
	}
	d := rowOf(t, admin, doc)
	if d.InvalidatedAt == nil || !d.InvalidatedAt.Equal(first) || *d.InvalidatedByName != "user1" || *d.InvalidatedReason != "ersetzt durch Neu" {
		t.Errorf("a date change must keep the record: %+v", d)
	}

	// Invalidating an already invalid document is no change and keeps the record.
	res, err := svc.SetValidity(ctx(), claims(admin), doc, docvalidity.Change{Valid: &no, Reason: "nochmal"})
	if err != nil || res.Changed {
		t.Fatalf("err = %v, result = %+v", err, res)
	}
	if d := rowOf(t, admin, doc); *d.InvalidatedReason != "ersetzt durch Neu" {
		t.Errorf("record = %+v", d)
	}

	// Reinstating clears it.
	if _, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{Valid: &yes}); err != nil {
		t.Fatal(err)
	}
	got, err = doclist.Get(ctx(), testDB, claims(owner), doc)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Valid || got.InvalidatedAt != nil || got.InvalidatedByName != nil || got.InvalidatedReason != nil {
		t.Errorf("reinstated: %+v", got.Document)
	}

	// Without a reason the record has none — nothing is made up.
	if _, err := svc.SetValidity(ctx(), claims(owner), doc, docvalidity.Change{Valid: &no}); err != nil {
		t.Fatal(err)
	}
	if d := rowOf(t, owner, doc); d.InvalidatedAt == nil || d.InvalidatedReason != nil {
		t.Errorf("no reason given: %+v", d)
	}
}

// TestLapsedListMatchesItsCount: the number a caller sees for "no longer
// applies" is the length of the list behind it, and an expired
// document that is also invalid counts once.
func TestLapsedListMatchesItsCount(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	svc := validityService(t)
	dept := newDepartment(t, "lapsedcount-"+randSuffix(), "approved", "")
	no := false
	past := time.Now().Add(-24 * time.Hour)

	expired := newDocument(t, "Abgelaufen", admin, true, dept)
	setUntil(t, expired, &past)
	invalid := newDocument(t, "Ungültig", admin, true, dept)
	both := newDocument(t, "Beides", admin, true, dept)
	setUntil(t, both, &past)
	current := newDocument(t, "Gilt", admin, true, dept)
	future := time.Now().Add(24 * time.Hour)
	setUntil(t, current, &future)
	for _, d := range []string{invalid, both} {
		if _, err := svc.SetValidity(ctx(), claims(admin), d, docvalidity.Change{Valid: &no}); err != nil {
			t.Fatal(err)
		}
	}

	page, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Departments: []string{dept}, Filter: docfilter.Filter{Validity: docfilter.ValidityLapsed}})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Documents) != 3 {
		t.Fatalf("total %d, listed %d, want 3", page.Total, len(page.Documents))
	}
	one, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Departments: []string{dept}, Limit: 1, Filter: docfilter.Filter{Validity: docfilter.ValidityLapsed}})
	if err != nil {
		t.Fatal(err)
	}
	if one.Total != page.Total {
		t.Errorf("the count from a one-row page (%d) must equal the list (%d)", one.Total, page.Total)
	}
	for _, d := range page.Documents {
		if d.DocumentID == current {
			t.Error("a document in force is not lapsed")
		}
	}
}
