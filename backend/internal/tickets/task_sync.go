package tickets

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// TaskTicket is the externally observed state of a ticket task.
type TaskTicket struct {
	ID           string `json:"idReadable"`
	Summary      string `json:"summary"`
	Description  string `json:"description"`
	Updated      int64  `json:"updated"`
	Resolved     *int64 `json:"resolved"`
	CustomFields []struct {
		Name  string `json:"name"`
		Value *struct {
			Name string `json:"name"`
		} `json:"value"`
	} `json:"customFields"`
}

func (t TaskTicket) State() string {
	for _, f := range t.CustomFields {
		if f.Name == "State" && f.Value != nil {
			return f.Value.Name
		}
	}
	return ""
}

func (s *Service) taskRequest(ctx context.Context, method, path string, body any, out any) error {
	if !s.CheckerOn() {
		return fmt.Errorf("YouTrack is not configured on the server")
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("YouTrack is unreachable: %s", strings.ReplaceAll(err.Error(), s.token, "[token]"))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("YouTrack returned HTTP %d for %s", resp.StatusCode, path)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("YouTrack returned an unreadable response for %s", path)
		}
	}
	return nil
}

// ReadTaskTicket fetches live data using the server-side YouTrack connection.
func (s *Service) ReadTaskTicket(ctx context.Context, id string) (TaskTicket, error) {
	var t TaskTicket
	n, err := Normalize(id)
	if err != nil {
		return t, err
	}
	err = s.taskRequest(ctx, http.MethodGet, "/api/issues/"+url.PathEscape(n)+"?fields=idReadable,summary,description,updated,resolved,customFields(name,value(name))", nil, &t)
	if err != nil {
		return t, err
	}
	if t.ID != n || t.State() == "" {
		return t, fmt.Errorf("YouTrack returned incomplete ticket state for %s", n)
	}
	return t, nil
}

type TaskWork struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Duration struct {
		Minutes int `json:"minutes"`
	} `json:"duration"`
}

func (s *Service) TaskWorkBooked(ctx context.Context, id, taskID string, minutes int) (bool, error) {
	items, err := s.taskWorkItems(ctx, id)
	if err != nil {
		return false, err
	}
	marker := "[task:" + taskID + "]"
	for _, item := range items {
		if strings.Contains(item.Text, marker) {
			if item.Duration.Minutes != minutes {
				return false, fmt.Errorf("existing YouTrack time booking for %s has a different duration", id)
			}
			return true, nil
		}
	}
	return false, nil
}

// HasTaskWork identifies a booking from an earlier attempt without assuming its
// duration. This lets a retried task recover after YouTrack succeeded but the
// task-list database write did not.
func (s *Service) HasTaskWork(ctx context.Context, id, taskID string) (bool, error) {
	items, err := s.taskWorkItems(ctx, id)
	if err != nil {
		return false, err
	}
	marker := "[task:" + taskID + "]"
	for _, item := range items {
		if strings.Contains(item.Text, marker) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) taskWorkItems(ctx context.Context, id string) ([]TaskWork, error) {
	var items []TaskWork
	err := s.taskRequest(ctx, http.MethodGet, "/api/issues/"+url.PathEscape(id)+"/timeTracking/workItems?fields=id,text,duration(minutes)&$top=1000", nil, &items)
	return items, err
}

// CompleteTaskTicket books measured time once, sets Done, and verifies both.
// The task UUID acts as a retry marker if the database update fails afterwards.
func (s *Service) CompleteTaskTicket(ctx context.Context, id, taskID, workText string, minutes int) error {
	if minutes < 5 || minutes%5 != 0 || minutes > 24*60 {
		return fmt.Errorf("duration_minutes must be a measured, five-minute-rounded value from 5 to 1440")
	}
	if strings.TrimSpace(workText) == "" {
		return fmt.Errorf("work_text is required for a ticket task")
	}
	marker := "[task:" + taskID + "]"
	items, err := s.taskWorkItems(ctx, id)
	if err != nil {
		return err
	}
	booked := false
	for _, item := range items {
		if strings.Contains(item.Text, marker) {
			if item.Duration.Minutes != minutes {
				return fmt.Errorf("existing YouTrack time booking for %s has a different duration", id)
			}
			booked = true
			break
		}
	}
	if !booked {
		var types []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := s.taskRequest(ctx, http.MethodGet, "/api/admin/timeTrackingSettings/workItemTypes?fields=id,name", nil, &types); err != nil {
			return err
		}
		typeID := ""
		for _, t := range types {
			if t.Name == "Entwicklung" {
				typeID = t.ID
				break
			}
		}
		if typeID == "" {
			return fmt.Errorf("YouTrack work item type Entwicklung is unavailable")
		}
		now := time.Now().UTC()
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).UnixMilli()
		payload := map[string]any{"duration": map[string]int{"minutes": minutes}, "date": day,
			"text": strings.TrimSpace(workText) + " " + marker, "type": map[string]string{"id": typeID}}
		if err := s.taskRequest(ctx, http.MethodPost, "/api/issues/"+url.PathEscape(id)+"/timeTracking/workItems", payload, nil); err != nil {
			return err
		}
	}
	items, err = s.taskWorkItems(ctx, id)
	if err != nil {
		return err
	}
	verified := false
	for _, item := range items {
		if strings.Contains(item.Text, marker) && item.Duration.Minutes == minutes {
			verified = true
			break
		}
	}
	if !verified {
		return fmt.Errorf("YouTrack time booking for %s could not be verified", id)
	}
	current, err := s.ReadTaskTicket(ctx, id)
	if err != nil {
		return err
	}
	if current.State() != "Done" {
		body := map[string]any{"customFields": []any{map[string]any{"name": "State", "$type": "StateIssueCustomField", "value": map[string]any{"name": "Done", "$type": "StateBundleElement"}}}}
		if err := s.taskRequest(ctx, http.MethodPost, "/api/issues/"+url.PathEscape(id)+"?fields=idReadable", body, nil); err != nil {
			return err
		}
	}
	current, err = s.ReadTaskTicket(ctx, id)
	if err != nil {
		return err
	}
	if current.State() != "Done" {
		return fmt.Errorf("YouTrack did not confirm Done for %s", id)
	}
	return nil
}
