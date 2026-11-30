package curator

import (
	"errors"
	"strings"
	"testing"
)

func TestGapKey(t *testing.T) {
	cases := map[string]string{
		"vpd zielwerte":            "vpd zielwerte",
		"zielwerte vpd":            "vpd zielwerte",
		"  zielwerte  vpd vpd ":    "vpd zielwerte",
		"ä b a":                    "a b ä",
		"stichprobe [masked] wert": "[masked] stichprobe wert",
		"":                         "",
	}
	for in, want := range cases {
		if got := GapKey(in); got != want {
			t.Errorf("GapKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGapDecisionRequest_Validate(t *testing.T) {
	ok := GapDecisionRequest{Key: "vpd zielwerte", Outcome: GapMissing, Reason: " fehlt ", Reference: " #1500 "}
	got, err := ok.Validate()
	if err != nil || got.Reason != "fehlt" || got.Reference != "#1500" {
		t.Fatalf("Validate = %+v, %v", got, err)
	}
	for name, c := range map[string]struct {
		req  GapDecisionRequest
		want error
	}{
		"key not normalized": {GapDecisionRequest{Key: "zielwerte vpd", Outcome: GapIgnore, Reason: "x"}, ErrGapKey},
		"empty key":          {GapDecisionRequest{Key: "", Outcome: GapIgnore, Reason: "x"}, ErrGapKey},
		"unknown outcome":    {GapDecisionRequest{Key: "vpd", Outcome: "later", Reason: "x"}, ErrGapOutcome},
		"blank reason":       {GapDecisionRequest{Key: "vpd", Outcome: GapIgnore, Reason: "  "}, ErrGapReason},
		"long reason":        {GapDecisionRequest{Key: "vpd", Outcome: GapIgnore, Reason: strings.Repeat("x", 501)}, ErrGapReason},
		"gap without ticket": {GapDecisionRequest{Key: "vpd", Outcome: GapMissing, Reason: "x"}, ErrGapReference},
		"reference too long": {GapDecisionRequest{Key: "vpd", Outcome: GapFindability, Reason: "x", Reference: strings.Repeat("x", 301)}, ErrGapReference},
	} {
		if _, err := c.req.Validate(); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
	if _, err := (GapDecisionRequest{Key: "vpd", Outcome: GapFindability, Reason: "x"}).Validate(); err != nil {
		t.Errorf("findability needs no reference: %v", err)
	}
}
