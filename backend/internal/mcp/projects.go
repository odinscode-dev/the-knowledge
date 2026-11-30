package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Projects and project_brief. A project ties together the key an agent files
// its working memory under, the repository, the ticket project and the departments of
// its documents; project_brief returns all of it in one call at the start of a session.

const (
	listProjectsToolName  = "list_projects"
	setProjectToolName    = "set_project"
	deleteProjectToolName = "delete_project"
	projectBriefToolName  = "project_brief"
)

// ProjectDepartment is a department of a project, as far as the caller can see it.
type ProjectDepartment struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Project is one project.
type Project struct {
	Key           string              `json:"key"`
	Name          string              `json:"name"`
	Description   string              `json:"description"`
	Repository    string              `json:"repository"`
	TicketProject string              `json:"ticket_project"`
	Departments   []ProjectDepartment `json:"departments"`
	CreatedAt     time.Time           `json:"created_at"`
	UpdatedAt     time.Time           `json:"updated_at"`
}

// ProjectChange is a set_project call; nil fields keep their stored value.
type ProjectChange struct {
	Key           string
	Name          *string
	Description   *string
	Repository    *string
	TicketProject *string
	Departments   *[]string
}

// ProjectStore is the capability behind the project tools (internal/project through
// the httpapi adapter). ErrProjectNotFound marks a missing key; other errors' texts
// are safe to show the model.
type ProjectStore interface {
	List(ctx context.Context, claimsJSON string) ([]Project, error)
	Get(ctx context.Context, claimsJSON, key string) (Project, bool, error)
	Set(ctx context.Context, claimsJSON string, c ProjectChange) (Project, error)
	Delete(ctx context.Context, claimsJSON, key string) error
}

// SetProjects adds the project tools' backing store to the server.
func (s *Server) SetProjects(p ProjectStore) { s.projects = p }

func projectsUnavailable() map[string]any {
	return toolError("projects are not available on this server")
}

func projectToolDefinitions() []any {
	keyField := map[string]any{"type": "string", "description": "The project key: short, the same one the working memory uses (e.g. the ticket prefix \"TK\"); matched ignoring case."}
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	return []any{
		map[string]any{
			"name":        listProjectsToolName,
			"title":       "List projects",
			"description": "Lists every registered project with its name, repository, ticket project and departments.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		map[string]any{
			"name":  setProjectToolName,
			"title": "Register or change a project",
			"description": "Registers a project under key, or changes the fields you send of an existing one (fields left out stay). " +
				"departments replaces the project's list (ids or names, see list_departments). Anyone may register a project; only its creator or an admin/supervisor may change it. Audited.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":            keyField,
					"name":           str("Optional. A readable name."),
					"description":    str("Optional. What the project is, in a sentence or two."),
					"repository":     str("Optional. Where its code lives, e.g. ssh://git@git.example.com:2222/org/project.git."),
					"ticket_project": str("Optional. The ticket project, e.g. TK in YouTrack."),
					"departments": map[string]any{
						"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 20,
						"description": "Optional. The departments the project's documents are filed under; replaces the stored list.",
					},
				},
				"required": []string{"key"},
			},
		},
		map[string]any{
			"name":        deleteProjectToolName,
			"title":       "Delete a project",
			"description": "Removes a project's registration. Its documents and anyone's working memory stay. Only its creator or an admin/supervisor. Ask the user first.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"key": keyField}, "required": []string{"key"}},
		},
		map[string]any{
			"name":  projectBriefToolName,
			"title": "Project brief",
			"description": "Everything to start a session on a project, in one call: the running TK version and the tools added since your account's last brief, " +
				"the project's registration (name, repository, ticket project, departments), " +
				"your working memory for it (newest first; reading extends the entries like recall), and the most recently changed documents in its departments. " +
				"Works for an unregistered key too (memory only). Call it at the start of a session instead of recall plus several searches.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": keyField,
					"limit": map[string]any{
						"type": "integer", "minimum": 1, "maximum": 30,
						"description": "Optional. At most this many memory entries and documents each (default 10).",
					},
				},
				"required": []string{"key"},
			},
		},
	}
}

func (s *Server) callProjects(ctx context.Context, claimsJSON, name string, args json.RawMessage) (map[string]any, *rpcError) {
	if name == projectBriefToolName {
		return s.callProjectBrief(ctx, claimsJSON, args)
	}
	if s.projects == nil {
		return projectsUnavailable(), nil
	}
	switch name {
	case listProjectsToolName:
		list, err := s.projects.List(ctx, claimsJSON)
		if err != nil {
			return toolError(err.Error()), nil
		}
		if len(list) == 0 {
			return textResult("No projects registered yet — set_project registers one.", map[string]any{"projects": []Project{}}), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d project(s):", len(list))
		for _, p := range list {
			b.WriteString("\n- " + projectLine(p))
		}
		return textResult(b.String(), map[string]any{"projects": list}), nil
	case setProjectToolName:
		var a struct {
			Key           string    `json:"key"`
			Name          *string   `json:"name"`
			Description   *string   `json:"description"`
			Repository    *string   `json:"repository"`
			TicketProject *string   `json:"ticket_project"`
			Departments   *[]string `json:"departments"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return argsError(err)
		}
		if strings.TrimSpace(a.Key) == "" {
			return toolError("key is required"), nil
		}
		p, err := s.projects.Set(ctx, claimsJSON, ProjectChange{Key: a.Key, Name: a.Name, Description: a.Description, Repository: a.Repository, TicketProject: a.TicketProject, Departments: a.Departments})
		if err != nil {
			return toolError(err.Error()), nil
		}
		return textResult("Project stored: "+projectLine(p), map[string]any{"project": p}), nil
	case deleteProjectToolName:
		var a struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return argsError(err)
		}
		if strings.TrimSpace(a.Key) == "" {
			return toolError("key is required"), nil
		}
		if err := s.projects.Delete(ctx, claimsJSON, a.Key); err != nil {
			return toolError(err.Error()), nil
		}
		return textResult(fmt.Sprintf("Project %q deleted (its documents and working memory stay).", strings.TrimSpace(a.Key)), map[string]any{"deleted": true}), nil
	}
	return toolError("unknown tool: " + name), nil
}

// briefDocsPerDepartment caps the documents read per department before the newest
// overall are picked.
const briefDocsPerDepartment = 10

func (s *Server) callProjectBrief(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	var a struct {
		Key   string `json:"key"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return argsError(err)
	}
	key := strings.TrimSpace(a.Key)
	if key == "" {
		return toolError("key is required"), nil
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 10
	}
	limit = min(limit, 30)

	var b strings.Builder
	structured := map[string]any{"key": key}

	// 0. The running version and what tools were added since the last brief.
	news, tools := s.toolNews(ctx, claimsJSON)
	b.WriteString(news + "\n")
	structured["tk"] = tools

	// 1. The registration.
	var project *Project
	if s.projects != nil {
		p, found, err := s.projects.Get(ctx, claimsJSON, key)
		switch {
		case err != nil:
			fmt.Fprintf(&b, "Project: could not be read (%s).\n", err)
		case found:
			project = &p
			structured["project"] = p
			b.WriteString("Project: " + projectLine(p) + "\n")
			if p.Description != "" {
				b.WriteString(p.Description + "\n")
			}
		default:
			fmt.Fprintf(&b, "Project %q is not registered (set_project registers it with repository, tickets and departments).\n", key)
		}
	}

	// 2. The caller's working memory for it.
	if s.memory != nil {
		entries, err := s.memory.Recall(ctx, claimsJSON, key, "", limit)
		switch {
		case err != nil:
			fmt.Fprintf(&b, "\nWorking memory: could not be read (%s).\n", err)
		case len(entries) == 0:
			b.WriteString("\nWorking memory: nothing noted for this project yet (remember adds notes).\n")
		default:
			fmt.Fprintf(&b, "\nWorking memory (%d, newest first):\n", len(entries))
			for _, e := range entries {
				fmt.Fprintf(&b, "- [%s, id=%s] %s\n", e.CreatedAt.Format("2006-01-02"), e.ID, e.Text)
			}
		}
		structured["memory"] = entries
	}

	// 3. Recently changed documents in its departments.
	if project != nil && s.lister != nil && len(project.Departments) > 0 {
		seen := map[string]bool{}
		var docs []DocumentSummary
		for _, d := range project.Departments {
			page, err := s.lister.ListDocuments(ctx, claimsJSON, DocumentListQuery{Department: d.ID, Sort: "updated", Order: "desc", Limit: briefDocsPerDepartment})
			if err != nil {
				continue
			}
			for _, doc := range page.Documents {
				if !seen[doc.DocumentID] {
					seen[doc.DocumentID] = true
					docs = append(docs, doc)
				}
			}
		}
		slices.SortFunc(docs, func(x, y DocumentSummary) int { return y.UpdatedAt.Compare(x.UpdatedAt) })
		docs = docs[:min(limit, len(docs))]
		if len(docs) == 0 {
			b.WriteString("\nDocuments: none visible in the project's departments yet.\n")
		} else {
			fmt.Fprintf(&b, "\nRecently changed documents (%d, newest first):\n", len(docs))
			for _, doc := range docs {
				fmt.Fprintf(&b, "- %q (document_id=%s, changed %s, status=%s)\n", doc.Title, doc.DocumentID, doc.UpdatedAt.Format("2006-01-02"), doc.Status)
			}
		}
		structured["documents"] = docs
	}
	// 4. Resolved tickets of its ticket project whose decision may not be recorded.
	if project != nil && project.TicketProject != "" && s.tickets != nil && s.tickets.CheckerOn() {
		if hints, err := s.tickets.Hints(ctx, claimsJSON, project.TicketProject); err == nil && len(hints) > 0 {
			b.WriteString("\n" + formatTicketHints(hints, true) + "\n")
			structured["ticket_hints"] = hints
		}
	}
	return textResult(strings.TrimRight(b.String(), "\n"), structured), nil
}

func projectLine(p Project) string {
	parts := []string{p.Key}
	if p.Name != "" {
		parts[0] += " — " + p.Name
	}
	if p.Repository != "" {
		parts = append(parts, "repository "+p.Repository)
	}
	if p.TicketProject != "" {
		parts = append(parts, "tickets "+p.TicketProject)
	}
	if len(p.Departments) > 0 {
		names := make([]string, len(p.Departments))
		for i, d := range p.Departments {
			names[i] = d.Name
		}
		parts = append(parts, "departments "+strings.Join(names, ", "))
	}
	return strings.Join(parts, "; ")
}

// textResult is a successful tool answer with text and structured content.
func textResult(text string, structured map[string]any) map[string]any {
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": text}},
		"structuredContent": structured,
		"isError":           false,
	}
}
