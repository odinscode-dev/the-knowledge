package tickets

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTaskTicketCompletionBooksOnceAndVerifies(t *testing.T) {
	state := "Open"
	bookings := 0
	var savedText string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("missing server token")
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/issues/TK-65" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"idReadable": "TK-65", "summary": "Ticket", "description": "Details", "updated": 123,
				"customFields": []any{map[string]any{"name": "State", "value": map[string]any{"name": state}}}})
		case r.URL.Path == "/api/admin/timeTrackingSettings/workItemTypes":
			_, _ = w.Write([]byte(`[{"id":"work-dev","name":"Entwicklung"}]`))
		case strings.HasSuffix(r.URL.Path, "/timeTracking/workItems") && r.Method == http.MethodGet:
			if bookings == 0 {
				_, _ = w.Write([]byte(`[]`))
			} else {
				_ = json.NewEncoder(w).Encode([]any{map[string]any{"id": "w1", "text": savedText, "duration": map[string]any{"minutes": 15}}})
			}
		case strings.HasSuffix(r.URL.Path, "/timeTracking/workItems") && r.Method == http.MethodPost:
			var body struct {
				Text string `json:"text"`
				Type struct {
					ID string `json:"id"`
				} `json:"type"`
				Duration struct {
					Minutes int `json:"minutes"`
				} `json:"duration"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body.Type.ID != "work-dev" || body.Duration.Minutes != 15 {
				t.Errorf("wrong work item: %+v", body)
			}
			savedText = body.Text
			bookings++
			_, _ = w.Write([]byte(`{}`))
		case r.URL.Path == "/api/issues/TK-65" && r.Method == http.MethodPost:
			var body struct {
				CustomFields []struct {
					Name  string `json:"name"`
					Value struct {
						Name string `json:"name"`
					} `json:"value"`
				} `json:"customFields"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if len(body.CustomFields) != 1 || body.CustomFields[0].Name != "State" || body.CustomFields[0].Value.Name != "Done" {
				t.Errorf("wrong state update: %+v", body)
			}
			state = "Done"
			_, _ = w.Write([]byte(`{"idReadable":"TK-65"}`))
		default:
			http.Error(w, "unexpected route", http.StatusNotFound)
		}
	}))
	defer server.Close()
	svc, err := New(nil, slog.Default(), server.URL, "test-token", "")
	if err != nil {
		t.Fatal(err)
	}
	before, err := svc.ReadTaskTicket(context.Background(), "TK-65")
	if err != nil || before.State() != "Open" || before.Updated != 123 {
		t.Fatalf("before: %+v, %v", before, err)
	}
	for i := 0; i < 2; i++ {
		if err := svc.CompleteTaskTicket(context.Background(), "TK-65", "task-uuid", "Implemented ticket", 15); err != nil {
			t.Fatal(err)
		}
	}
	if bookings != 1 || state != "Done" || !strings.Contains(savedText, "[task:task-uuid]") {
		t.Fatalf("bookings=%d, state=%q, text=%q", bookings, state, savedText)
	}
}
