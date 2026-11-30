package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/odinscode-dev/the-knowledge/internal/buildinfo"
)

// The tool catalog: which category every tool belongs to and who may use it. A
// client that loads only tool names and searches them by keyword finds a tool by its
// category ("task list", "scan import") because every description starts with it;
// list_tools shows the tools by category, limited to what the calling token may use;
// the instructions at connection list the same categories. Every registered tool must
// appear here: buildRegistry stops the server otherwise.

// access says who may use a tool, beyond the token's scope and secrets permission.
type access int

const (
	everyone access = iota
	// user1Up: admin, supervisor and user1.
	user1Up
	// supervisorUp: admin and supervisor.
	supervisorUp
	adminOnly
)

// allows reports whether a role may use a tool of this access level. An unknown
// role is treated like the most restricted one.
func (a access) allows(role string) bool {
	switch a {
	case adminOnly:
		return role == "admin"
	case supervisorUp:
		return role == "admin" || role == "supervisor"
	case user1Up:
		return role == "admin" || role == "supervisor" || role == "user1"
	}
	return true
}

type catalogEntry struct {
	category string
	access   access
}

// toolCategories is the order categories are shown in, with their tools.
var toolCategories = []struct {
	name  string
	tools map[string]access
}{
	{"Search and reading", map[string]access{
		"search_knowledge": everyone, "read_knowledge": everyone, "list_knowledge": everyone,
		"explore_relationships": everyone, "list_knowledge_versions": everyone, "read_knowledge_version": everyone,
	}},
	{"Writing", map[string]access{
		"add_knowledge": everyone, "update_knowledge": everyone, "patch_knowledge": everyone, "restore_knowledge_version": everyone,
	}},
	{"Approval and validity", map[string]access{
		"approve_knowledge": supervisorUp, "reject_knowledge": supervisorUp, "set_knowledge_validity": everyone,
		"expiring_knowledge": everyone, "invalid_knowledge": everyone,
	}},
	{"Trash", map[string]access{
		"delete_knowledge": everyone, "list_trash": everyone, "restore_knowledge": everyone,
		"purge_knowledge": supervisorUp, "purge_document_versions": supervisorUp,
	}},
	{"Attachments", map[string]access{
		"upload_attachment": everyone, "list_attachments": everyone, "read_attachment": everyone, "delete_attachment": everyone,
	}},
	{"Groups and people", map[string]access{
		"list_groups": everyone, "list_users": user1Up, "list_group_members": everyone, "create_group": everyone,
		"rename_group": everyone, "delete_group": everyone, "add_group_member": everyone, "remove_group_member": everyone,
	}},
	{"Departments", map[string]access{
		"list_departments": everyone, "create_department": everyone, "update_department": everyone, "delete_department": everyone,
		"attach_group_to_department": supervisorUp, "detach_group_from_department": supervisorUp,
		"assign_document_to_department": everyone, "unassign_document_from_department": everyone,
		"list_orphaned_knowledge": supervisorUp,
	}},
	{"Operations", map[string]access{
		"read_settings": everyone, "system_overview": supervisorUp, "security_alerts": supervisorUp, "backup_status": supervisorUp,
		"curator_findings": supervisorUp, "curator_gaps": supervisorUp, "read_audit_log": supervisorUp,
	}},
	{"Working memory", map[string]access{
		"remember": everyone, "recall": everyone, "forget": everyone, "list_memory": everyone, "promote_memory": everyone,
	}},
	{"Projects and tickets", map[string]access{
		"list_projects": everyone, "set_project": everyone, "delete_project": everyone, "project_brief": everyone,
		"link_tickets": everyone, "documents_for_ticket": everyone, "ticket_hints": everyone,
	}},
	{"Task lists", map[string]access{
		"create_task_list": everyone, "list_task_lists": everyone, "task_list_status": everyone, "next_task": everyone,
		"finish_task": everyone, "note_task": everyone, "answer_task": everyone, "close_task_list": everyone,
		"add_task": everyone, "remove_task": everyone, "reorder_tasks": everyone,
	}},
	{"Books and scan imports", map[string]access{
		"list_books": everyone, "list_imports": everyone, "read_import": everyone, "update_import_page": everyone, "finish_import": everyone,
	}},
	{"Secrets", map[string]access{
		"list_secrets": everyone, "call_with_secret": everyone, "ssh_with_secret": everyone,
	}},
	{"Accounts and settings", map[string]access{
		"create_user": adminOnly, "update_user": adminOnly, "delete_user": adminOnly, "update_settings": adminOnly,
	}},
	{"Help", map[string]access{
		"read_handbook": everyone, listToolsToolName: everyone,
	}},
}

// catalog is toolCategories by tool name.
var catalog = func() map[string]catalogEntry {
	out := map[string]catalogEntry{}
	for _, c := range toolCategories {
		for name, a := range c.tools {
			if _, dup := out[name]; dup {
				panic(fmt.Sprintf("mcp: tool %q is in two categories", name))
			}
			out[name] = catalogEntry{category: c.name, access: a}
		}
	}
	return out
}()

// secretTools need a token that may use secrets.
var secretTools = map[string]bool{"list_secrets": true, "call_with_secret": true, "ssh_with_secret": true}

// withCategory puts the tool's category in front of its description.
func withCategory(name, description string) string {
	return "[" + catalog[name].category + "] " + description
}

// summary is the first sentence of a description, without a leading all-capitals
// sentence such as "ADMIN ONLY." (list_tools says who may use a tool on its own).
func summary(description string) string {
	rest := strings.TrimSpace(description)
	for {
		sentence, after := firstSentence(rest)
		if after != "" && sentence == strings.ToUpper(sentence) && strings.IndexFunc(sentence, unicode.IsLetter) >= 0 {
			rest = after
			continue
		}
		return sentence
	}
}

func firstSentence(s string) (string, string) {
	depth := 0
	for i := 0; i < len(s)-1; i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case '.':
			if s[i+1] != ' ' || depth > 0 || strings.HasSuffix(s[:i+1], "e.g.") || strings.HasSuffix(s[:i+1], "i.e.") {
				continue
			}
			return s[:i+1], strings.TrimSpace(s[i+1:])
		}
	}
	return s, ""
}

// toolFilterKey carries what the transport knows about the calling token: which
// tools its scopes allow.
type toolFilterKey struct{}

// WithToolFilter marks ctx with the tools the calling token's scopes allow. Without
// it every tool counts as allowed by scope (tests, a web session).
func WithToolFilter(ctx context.Context, allowed func(tool string) bool) context.Context {
	return context.WithValue(ctx, toolFilterKey{}, allowed)
}

func scopeAllows(ctx context.Context, tool string) bool {
	if f, ok := ctx.Value(toolFilterKey{}).(func(string) bool); ok {
		return f(tool)
	}
	return true
}

// ToolViews remembers which tools an account's last project_brief knew, so the next
// one can name what was added since.
type ToolViews interface {
	// Seen stores current as the account's known tools and returns what it knew
	// before; known is false on the account's first brief.
	Seen(ctx context.Context, claimsJSON string, current []string, version string) (before []string, known bool, err error)
}

// SetToolViews adds the store project_brief uses to name new tools.
func (s *Server) SetToolViews(v ToolViews) { s.toolViews = v }

// toolNews is the start of project_brief: the running version and the tools added
// since this account's last brief that the caller may use.
func (s *Server) toolNews(ctx context.Context, claimsJSON string) (string, map[string]any) {
	out := map[string]any{"version": buildinfo.Version}
	line := "TK version " + buildinfo.Version + "."
	if s.toolViews == nil {
		return line + "\n", out
	}
	current := make([]string, 0, len(registeredTools()))
	for _, t := range registeredTools() {
		current = append(current, t.name)
	}
	before, known, err := s.toolViews.Seen(ctx, claimsJSON, current, buildinfo.Version)
	if err != nil {
		s.logger.Error("project_brief: tool views failed", "err", err)
		return line + "\n", out
	}
	if !known {
		return line + " list_tools shows the tools by category.\n", out
	}
	old := make(map[string]bool, len(before))
	for _, n := range before {
		old[n] = true
	}
	role := "admin"
	if s.roles != nil {
		if r, err := s.roles.Role(ctx, claimsJSON); err == nil {
			role = r
		}
	}
	var added []listedTool
	for _, t := range registeredTools() {
		if old[t.name] || !catalog[t.name].access.allows(role) || !scopeAllows(ctx, t.name) || (secretTools[t.name] && !secretsAccess(ctx)) {
			continue
		}
		desc, _ := t.def()["description"].(string)
		added = append(added, listedTool{Name: t.name, Summary: summary(desc), ReadOnly: t.hint.readOnly})
	}
	if len(added) == 0 {
		return line + "\n", out
	}
	out["new_tools"] = added
	var b strings.Builder
	fmt.Fprintf(&b, "%s New tools since your last brief (if your client does not offer them, reconnect to the server):\n", line)
	for _, t := range added {
		fmt.Fprintf(&b, "- %s [%s]: %s\n", t.Name, catalog[t.Name].category, t.Summary)
	}
	return b.String(), out
}

// RoleReader tells list_tools the caller's role (admin, supervisor, user1, user2).
type RoleReader interface {
	Role(ctx context.Context, claimsJSON string) (string, error)
}

// SetRoleReader adds the role lookup list_tools filters by.
func (s *Server) SetRoleReader(r RoleReader) { s.roles = r }

const listToolsToolName = "list_tools"

func listToolsToolDefinitions() []any {
	return []any{map[string]any{
		"name":  listToolsToolName,
		"title": "List the tools by category",
		"description": "Lists the tools this token may use, by category, with one line each. Use it when you look for a tool " +
			"for a job (\"is there something for task lists?\") or when a tool named in the Agent Guide seems to be missing: " +
			"if it is listed here but your client does not offer it, your client's tool list is out of date — reconnect to " +
			"the server. Tools the token may not use (role, read-only scope, no secrets permission) are left out and counted.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"category": map[string]any{"type": "string", "description": "Optional. Only this category, e.g. \"Task lists\"."},
			},
		},
	}}
}

// listedTool is one line of list_tools.
type listedTool struct {
	Name     string `json:"name"`
	Summary  string `json:"summary"`
	ReadOnly bool   `json:"read_only"`
}

type listedCategory struct {
	Name  string       `json:"name"`
	Tools []listedTool `json:"tools"`
}

func (s *Server) callListTools(ctx context.Context, claimsJSON, _ string, args json.RawMessage) (map[string]any, *rpcError) {
	var a struct {
		Category string `json:"category"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}
	role := ""
	if s.roles != nil {
		r, err := s.roles.Role(ctx, claimsJSON)
		if err != nil {
			s.logger.Error("list_tools: role lookup failed", "err", err)
			return toolError("could not determine your role; try again"), nil
		}
		role = r
	} else {
		role = "admin"
	}
	want := strings.TrimSpace(a.Category)
	if want != "" && !knownCategory(want) {
		return toolError(fmt.Sprintf("no category %q; call list_tools without arguments to see all", want)), nil
	}
	cats, hidden := s.visibleTools(ctx, role, want)
	var b strings.Builder
	for _, c := range cats {
		fmt.Fprintf(&b, "%s:\n", c.Name)
		for _, t := range c.Tools {
			fmt.Fprintf(&b, "- %s: %s\n", t.Name, t.Summary)
		}
		b.WriteString("\n")
	}
	if hidden > 0 {
		fmt.Fprintf(&b, "%d more tool(s) exist that this token may not use (role %s, its scopes or secrets permission).\n", hidden, role)
	}
	return textResult(strings.TrimSpace(b.String()), map[string]any{"categories": cats, "hidden": hidden, "role": role}), nil
}

func knownCategory(name string) bool {
	for _, c := range toolCategories {
		if strings.EqualFold(c.name, name) {
			return true
		}
	}
	return false
}

// visibleTools groups the registered tools by category, in registry order within a
// category, leaving out what this caller may not use.
func (s *Server) visibleTools(ctx context.Context, role, only string) ([]listedCategory, int) {
	hidden := 0
	var out []listedCategory
	for _, c := range toolCategories {
		if only != "" && !strings.EqualFold(c.name, only) {
			continue
		}
		lc := listedCategory{Name: c.name, Tools: []listedTool{}}
		for _, t := range registeredTools() {
			if catalog[t.name].category != c.name {
				continue
			}
			if !catalog[t.name].access.allows(role) || !scopeAllows(ctx, t.name) || (secretTools[t.name] && !secretsAccess(ctx)) {
				hidden++
				continue
			}
			desc, _ := t.def()["description"].(string)
			lc.Tools = append(lc.Tools, listedTool{Name: t.name, Summary: summary(desc), ReadOnly: t.hint.readOnly})
		}
		if len(lc.Tools) > 0 {
			out = append(out, lc)
		}
	}
	return out, hidden
}

// registeredTools is the registry, reached through a function set at init so the
// handlers that read it do not make the registry depend on itself.
var registeredTools func() []registeredTool

func init() { registeredTools = func() []registeredTool { return registry } }

// toolOverview is the tools part of the instructions at connection: every category
// with its tools' names, built from the registry so it cannot fall behind.
func toolOverview() string {
	var b strings.Builder
	b.WriteString("Tools by category (list_tools gives one line on each and leaves out what this token may not use; " +
		"each tool's own description has the details):\n")
	for _, c := range toolCategories {
		var names []string
		for _, t := range registeredTools() {
			if catalog[t.name].category == c.name {
				names = append(names, t.name)
			}
		}
		fmt.Fprintf(&b, "- %s: %s\n", c.name, strings.Join(names, ", "))
	}
	return b.String()
}
