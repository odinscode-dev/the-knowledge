package docfilter

import (
	"errors"
	"strings"
	"testing"
)

func TestParseStatus(t *testing.T) {
	for _, s := range []string{"", "approved", "pending", "rejected"} {
		if _, err := Parse(s, "", ""); err != nil {
			t.Errorf("status %q: %v", s, err)
		}
	}
	if _, err := Parse("done", "", ""); !errors.Is(err, ErrInvalidStatus) {
		t.Errorf("unknown status: %v, want ErrInvalidStatus", err)
	}
}

// Waiting and rejected drafts are told apart: pending excludes the rejected ones.
func TestSQLSeparatesPendingFromRejected(t *testing.T) {
	sql := SQL(3)
	if !strings.Contains(sql, "= 'pending' and d.approved_at is null and d.rejected_at is null") {
		t.Error("pending must exclude rejected documents")
	}
	if !strings.Contains(sql, "= 'rejected' and d.rejected_at is not null") {
		t.Error("rejected must match documents with rejected_at")
	}
}

func TestStatusOf(t *testing.T) {
	for _, tc := range []struct {
		approved, rejected bool
		want               Status
	}{
		{true, false, StatusApproved}, {false, false, StatusPending}, {false, true, StatusRejected},
	} {
		if got := StatusOf(tc.approved, tc.rejected); got != tc.want {
			t.Errorf("StatusOf(%v, %v) = %q, want %q", tc.approved, tc.rejected, got, tc.want)
		}
	}
}
