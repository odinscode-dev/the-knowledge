package ingest

import (
	"errors"
	"testing"
)

func TestDecideApproval(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		name                        string
		canSeeAll, approvalRequired bool
		approveNow                  *bool
		wantApproved                bool
		wantErr                     error
	}{
		{"staff default, switch on", true, true, nil, true, nil},
		{"staff default, switch off", true, false, nil, true, nil},
		{"staff asks for a draft, switch on", true, true, &no, false, nil},
		{"staff asks for a draft, switch off", true, false, &no, false, nil},
		{"staff approves at once", true, true, &yes, true, nil},
		{"user waits when the switch is on", false, true, nil, false, nil},
		{"user is approved when the switch is off", false, false, nil, true, nil},
		{"user may ask for review", false, false, &no, false, nil},
		{"user may not approve at once, switch on", false, true, &yes, false, ErrApproveNowForbidden},
		{"user may not approve at once, switch off", false, false, &yes, false, ErrApproveNowForbidden},
	}
	for _, tc := range tests {
		got, err := decideApproval(tc.canSeeAll, tc.approvalRequired, tc.approveNow)
		if !errors.Is(err, tc.wantErr) || got != tc.wantApproved {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", tc.name, got, err, tc.wantApproved, tc.wantErr)
		}
	}
}
