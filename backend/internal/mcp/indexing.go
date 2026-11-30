package mcp

import "fmt"

// writeIndexNote tells the agent, after add_knowledge/update_knowledge, that the
// document is stored and what "indexing" means for it: the write does not wait
// for the embedding service, so the agent should neither retry nor store it twice.
func writeIndexNote(indexStatus string) string {
	if indexStatus != "indexing" {
		return ""
	}
	return " The document is saved; its passages are embedded and its graph links written in the background, usually within moments. Until then search_knowledge finds it by its words (not yet by meaning) and read_knowledge reads it in full; read_knowledge shows index_status and graph_status once done. Do not store it again."
}

// indexNote is the line read_knowledge adds when the document is not (yet) fully in the
// search index or its graph links failed.
func indexNote(indexStatus, indexDetail, graphStatus, graphDetail string) string {
	var note string
	switch indexStatus {
	case "indexing":
		note = "Search index: still indexing in the background — found by its words, not yet by meaning."
		if indexDetail != "" {
			note += " Last attempt: " + indexDetail
		}
	case "failed":
		note = "Search index: failed — " + indexDetail
	}
	if graphStatus == "failed" {
		if note != "" {
			note += "\n"
		}
		note += fmt.Sprintf("Graph links: failed — %s", graphDetail)
	}
	return note
}
