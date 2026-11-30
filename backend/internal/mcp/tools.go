package mcp

import (
	"context"
	"encoding/json"
	"fmt"
)

// The tool registry. Every MCP tool is one entry here: its definition, what it
// does to the store (the annotation hint) and its handler. tools/list, tools/call and
// the annotations all read this one list, so a tool cannot be listed without a handler,
// called without being listed, or ship without an annotation — before, each tool lived
// in a name constant, a definition, a toolHints entry and a case of a long switch,
// four places that could drift apart.
//
// Adding a tool: write its definition function and handler (in the file of its area),
// then add one entry below.

// handler runs one tool call. The arguments are the raw JSON the client sent.
type handler func(s *Server, ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError)

// toolSpec is one registry entry. name is taken from the definition, never repeated.
type toolSpec struct {
	def  func() map[string]any
	hint toolHint
	call handler
}

// noArgs adapts a handler that takes no arguments.
func noArgs(fn func(s *Server, ctx context.Context, claimsJSON string) (map[string]any, *rpcError)) handler {
	return func(s *Server, ctx context.Context, claimsJSON string, _ json.RawMessage) (map[string]any, *rpcError) {
		return fn(s, ctx, claimsJSON)
	}
}

// byName adapts a handler shared by several tools that tells them apart by name.
func byName(name string, fn func(s *Server, ctx context.Context, claimsJSON, name string, args json.RawMessage) (map[string]any, *rpcError)) handler {
	return func(s *Server, ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
		return fn(s, ctx, claimsJSON, name, args)
	}
}

// defFrom picks one definition out of a function that builds several.
func defFrom(list func() []any, name string) func() map[string]any {
	return func() map[string]any {
		for _, t := range list() {
			if def, ok := t.(map[string]any); ok && def["name"] == name {
				return def
			}
		}
		panic("mcp: no definition named " + name)
	}
}

// grouped registers every tool of a definition list that shares one by-name handler;
// hints gives each its annotation.
func grouped(list func() []any, hints map[string]toolHint, fn func(s *Server, ctx context.Context, claimsJSON, name string, args json.RawMessage) (map[string]any, *rpcError)) []toolSpec {
	var out []toolSpec
	for _, t := range list() {
		name := t.(map[string]any)["name"].(string)
		hint, ok := hints[name]
		if !ok {
			panic("mcp: no hint for " + name)
		}
		out = append(out, toolSpec{def: defFrom(list, name), hint: hint, call: byName(name, fn)})
	}
	return out
}

// registryList is the order tools/list shows them in.
func registryList() []toolSpec {
	specs := []toolSpec{
		// Search and reading.
		{toolDefinition, reads, (*Server).callSearch},
		// Writing.
		{ingestToolDefinition, adds, (*Server).callIngest},
		{updateToolDefinition, replaces, (*Server).callUpdate},
		{patchToolDefinition, replaces, (*Server).callPatch},
		{setValidityToolDefinition, sets, (*Server).callSetValidity},
		{approveToolDefinition, sets, (*Server).callApprove},
		{rejectToolDefinition, sets, (*Server).callReject},
		{listVersionsToolDefinition, reads, (*Server).callListVersions},
		{readVersionToolDefinition, reads, (*Server).callReadVersion},
		{restoreVersionToolDefinition, replaces, (*Server).callRestoreVersion},
		{lapsedToolDefinition, reads, (*Server).callLapsed},
		{deleteToolDefinition, removes, (*Server).callDelete},
		{listTrashToolDefinition, reads, noArgs((*Server).callListTrash)},
		{restoreToolDefinition, sets, func(s *Server, ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
			return s.callRestoreOrPurge(ctx, claimsJSON, args, false)
		}},
		{purgeToolDefinition, removes, func(s *Server, ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
			return s.callRestoreOrPurge(ctx, claimsJSON, args, true)
		}},
		{purgeVersionsToolDefinition, removes, (*Server).callPurgeVersions},
		{exploreToolDefinition, reads, (*Server).callExplore},
		// Groups and people.
		{listGroupsToolDefinition, reads, noArgs((*Server).callListGroups)},
		{listUsersToolDefinition, reads, (*Server).callListUsers},
		{listGroupMembersToolDefinition, reads, (*Server).callListGroupMembers},
		{createGroupToolDefinition, adds, (*Server).callCreateGroup},
		{renameGroupToolDefinition, replaces, (*Server).callRenameGroup},
		{deleteGroupToolDefinition, removes, (*Server).callDeleteGroup},
		{addGroupMemberToolDefinition, sets, (*Server).callAddGroupMember},
		{removeGroupMemberToolDefinition, removes, (*Server).callRemoveGroupMember},
		// Departments.
		{listDepartmentsToolDefinition, reads, noArgs((*Server).callListDepartments)},
		{createDepartmentToolDefinition, adds, (*Server).callCreateDepartment},
		{updateDepartmentToolDefinition, replaces, (*Server).callUpdateDepartment},
		{deleteDepartmentToolDefinition, removes, (*Server).callDeleteDepartment},
		{attachGroupToolDefinition, sets, (*Server).callAttachGroup},
		{detachGroupToolDefinition, removes, (*Server).callDetachGroup},
		{assignDocumentToolDefinition, sets, (*Server).callAssignDocument},
		{unassignDocumentToolDefinition, removes, (*Server).callUnassignDocument},
		{listOrphanedToolDefinition, reads, noArgs((*Server).callListOrphaned)},
		// Attachments.
		{uploadAttachmentToolDefinition, adds, (*Server).callUploadAttachment},
		{listAttachmentsToolDefinition, reads, (*Server).callListAttachments},
		{deleteAttachmentToolDefinition, removes, (*Server).callDeleteAttachment},
		// Validity, lists, audit.
		{expiringToolDefinition, reads, (*Server).callExpiringSoon},
		{listKnowledgeToolDefinition, reads, (*Server).callListKnowledge},
		{readKnowledgeToolDefinition, reads, (*Server).callReadKnowledge},
		{readAuditToolDefinition, reads, (*Server).callReadAudit},
	}
	// Operations, read-only (operator.go).
	specs = append(specs, grouped(operatorToolDefinitions, map[string]toolHint{
		readSettingsToolName: reads, systemOverviewToolName: reads, securityAlertsToolName: reads, backupStatusToolName: reads,
	}, (*Server).callOperator)...)
	specs = append(specs,
		toolSpec{curatorToolDefinition, reads, (*Server).callCurator},
		toolSpec{curatorGapsToolDefinition, reads, (*Server).callCuratorGaps},
		toolSpec{readAttachmentToolDefinition, reads, (*Server).callReadAttachment},
	)
	// Working memory (memory.go). recall moves the expiry of what it returns, but that
	// is bookkeeping on the caller's own private notes, not a change anyone else could
	// see — marked as a read so a client does not hold the start-of-session recall
	// behind a confirmation. promote_memory adds a document (and drops the note it
	// came from, whose content lives on in the document).
	specs = append(specs, grouped(memoryToolDefinitions, map[string]toolHint{
		rememberToolName: adds, recallToolName: reads, listMemoryToolName: reads, forgetToolName: removes, promoteMemoryToolName: adds,
	}, (*Server).callMemory)...)
	// Projects (projects.go). project_brief extends the memory entries it shows,
	// like recall: bookkeeping on the caller's own notes, so a read.
	specs = append(specs, grouped(projectToolDefinitions, map[string]toolHint{
		listProjectsToolName: reads, setProjectToolName: sets, deleteProjectToolName: removes, projectBriefToolName: reads,
	}, (*Server).callProjects)...)
	// Task lists (tasks.go). next_task reserves a task, finish/answer/close change
	// states: none of them removes anything.
	specs = append(specs, grouped(taskToolDefinitions, map[string]toolHint{
		createTaskListToolName: adds, listTaskListsToolName: reads, taskListStatusToolName: reads,
		"add_task": adds, "remove_task": removes, "reorder_tasks": sets,
		nextTaskToolName: sets, finishTaskToolName: sets, noteTaskToolName: adds, answerTaskToolName: sets, closeTaskListToolName: sets,
	}, (*Server).callTasks)...)
	// The handbook (handbook.go): the same explanations people read.
	specs = append(specs, grouped(handbookToolDefinitions, map[string]toolHint{readHandbookToolName: reads}, (*Server).callHandbook)...)
	// The tools themselves, by category (catalog.go).
	specs = append(specs, grouped(listToolsToolDefinitions, map[string]toolHint{listToolsToolName: reads}, (*Server).callListTools)...)
	// Books used as sources (books.go).
	specs = append(specs, grouped(bookToolDefinitions, map[string]toolHint{listBooksToolName: reads}, (*Server).callBooks)...)
	// Scan imports (imports.go): corrections are to the caller's own draft.
	specs = append(specs, grouped(importToolDefinitions, map[string]toolHint{
		listImportsToolName: reads, readImportToolName: reads, updateImportPageToolName: sets, finishImportToolName: adds,
	}, (*Server).callImports)...)
	// Tickets (tickets.go).
	specs = append(specs, grouped(ticketToolDefinitions, map[string]toolHint{
		linkTicketsToolName: sets, documentsForTicketToolName: reads, ticketHintsToolName: reads,
	}, (*Server).callTickets)...)
	// Secrets through TK (secrets.go): the call reaches other services and may change
	// something there, so it is destructive and open-world.
	specs = append(specs, grouped(secretToolDefinitions, map[string]toolHint{
		listSecretsToolName:    reads,
		callWithSecretToolName: {destructive: true, openWorld: true},
		sshWithSecretToolName:  {destructive: true, openWorld: true},
	}, (*Server).callSecrets)...)
	// Accounts and settings, admin only (accounts.go).
	specs = append(specs, grouped(adminToolDefinitions, map[string]toolHint{
		createUserToolName: adds, updateUserToolName: replaces, deleteUserToolName: removes, updateSettingsToolName: replaces,
	}, (*Server).callAdmin)...)
	return specs
}

// registeredTool is a registry entry with its name resolved.
type registeredTool struct {
	name string
	toolSpec
}

// registry is built once; a duplicate name or a definition without one is a
// programming error and stops the server at start, not at the first call.
var registry, registryByName = buildRegistry(registryList())

func buildRegistry(specs []toolSpec) ([]registeredTool, map[string]registeredTool) {
	list := make([]registeredTool, 0, len(specs))
	byName := make(map[string]registeredTool, len(specs))
	for _, spec := range specs {
		name, _ := spec.def()["name"].(string)
		if name == "" {
			panic("mcp: a tool definition has no name")
		}
		if _, dup := byName[name]; dup {
			panic(fmt.Sprintf("mcp: tool %q registered twice", name))
		}
		if spec.call == nil {
			panic(fmt.Sprintf("mcp: tool %q has no handler", name))
		}
		if _, ok := catalog[name]; !ok {
			panic(fmt.Sprintf("mcp: tool %q has no category in catalog.go", name))
		}
		t := registeredTool{name: name, toolSpec: spec}
		list = append(list, t)
		byName[name] = t
	}
	return list, byName
}

// KnownTool reports whether name is a registered tool — for the transport, which
// measures tool calls by name and must not grow a series per made-up name.
func KnownTool(name string) bool {
	_, ok := registryByName[name]
	return ok
}

// toolDefinitions is the tools/list answer: every registered definition, annotated.
func toolDefinitions() []any {
	out := make([]any, 0, len(registry))
	for _, t := range registry {
		def := t.def()
		def["description"] = withCategory(t.name, def["description"].(string))
		def["annotations"] = annotationsFor(t.hint)
		out = append(out, def)
	}
	return out
}

// toolsCall dispatches a tools/call to the registered handler.
func (s *Server) toolsCall(ctx context.Context, claimsJSON string, params json.RawMessage) (map[string]any, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	t, ok := registryByName[p.Name]
	if !ok {
		return toolError("unknown tool: " + p.Name + ". This server offers no tool by that name. If the Agent Guide or " +
			"list_tools names it, your client's tool list is out of date (the server was updated since you connected): " +
			"reconnect to the server so the client fetches the list again. list_tools shows the tools this token may use."), nil
	}
	return t.call(s, ctx, claimsJSON, p.Arguments)
}
