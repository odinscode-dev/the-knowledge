package doclist

import (
	"errors"
	"testing"
	"time"
)

func TestDecodeCursor_RefusesValuesThatWouldNotCast(t *testing.T) {
	const id = "35675b2b-81af-47d4-8361-3e041b2ecaf4"
	ts := time.Date(2026, 9, 26, 13, 21, 49, 0, time.UTC).Format(time.RFC3339Nano)
	good, err := encodeCursor(cursor{Sort: SortCreated, Order: OrderAsc, Value: ts, ID: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeCursor(good, SortCreated, OrderAsc); err != nil {
		t.Fatalf("a cursor we issued: %v", err)
	}
	title, _ := encodeCursor(cursor{Sort: SortTitle, Order: OrderAsc, Value: "Agent Guide", ID: id})
	if _, err := decodeCursor(title, SortTitle, OrderAsc); err != nil {
		t.Fatalf("a title cursor is not a timestamp: %v", err)
	}
	for name, c := range map[string]cursor{
		"id is not a uuid":     {Sort: SortCreated, Order: OrderAsc, Value: ts, ID: "zzz"},
		"value is not a date":  {Sort: SortCreated, Order: OrderAsc, Value: "notadate", ID: id},
		"updated, bad value":   {Sort: SortUpdated, Order: OrderAsc, Value: "x", ID: id},
		"title, id not a uuid": {Sort: SortTitle, Order: OrderAsc, Value: "A", ID: "1; drop"},
	} {
		raw, _ := encodeCursor(c)
		sort := c.Sort
		if _, err := decodeCursor(raw, sort, OrderAsc); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("%s: err = %v, want ErrInvalidCursor", name, err)
		}
	}
}
