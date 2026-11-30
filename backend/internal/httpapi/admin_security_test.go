package httpapi

import (
	"testing"
	"time"
)

func TestAlertWindow(t *testing.T) {
	for hours, want := range map[int]time.Duration{
		0:                       defaultAlertWindow,
		-5:                      defaultAlertWindow,
		6:                       6 * time.Hour,
		99999999999:             maxAlertWindowHours * time.Hour,
		maxAlertWindowHours + 1: maxAlertWindowHours * time.Hour,
	} {
		if got := alertWindow(hours); got != want {
			t.Errorf("alertWindow(%d) = %v, want %v", hours, got, want)
		}
	}
}
