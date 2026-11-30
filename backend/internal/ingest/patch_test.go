package ingest

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestLineBreaksBetween(t *testing.T) {
	in := []string{"# A\nText.", "# B\nMehr.\n", "# C\nEnde."}
	got := lineBreaksBetween(in, []int{-1, -1, -1})
	want := []string{"# A\nText.\n", "# B\nMehr.\n", "# C\nEnde."}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if in[0] != "# A\nText." {
		t.Error("lineBreaksBetween changed its input")
	}
}

func TestApplyEdits(t *testing.T) {
	old := []string{"a", "b", "c"}
	cases := []struct {
		name  string
		edits []ChunkEdit
		want  []string
		err   string
	}{
		{"replace", []ChunkEdit{{Op: EditReplace, Chunk: 2, Chunks: []string{"B"}}}, []string{"a", "B", "c"}, ""},
		{"replace with two", []ChunkEdit{{Op: EditReplace, Chunk: 1, Chunks: []string{"x", "y"}}}, []string{"x", "y", "b", "c"}, ""},
		{"insert before", []ChunkEdit{{Op: EditInsert, Chunk: 3, Chunks: []string{"n"}}}, []string{"a", "b", "n", "c"}, ""},
		{"delete", []ChunkEdit{{Op: EditDelete, Chunk: 1}}, []string{"b", "c"}, ""},
		{"append", []ChunkEdit{{Op: EditAppend, Chunks: []string{"z"}}}, []string{"a", "b", "c", "z"}, ""},
		{
			"numbers refer to the stored document, order does not matter",
			[]ChunkEdit{{Op: EditDelete, Chunk: 1}, {Op: EditReplace, Chunk: 3, Chunks: []string{"C"}}, {Op: EditInsert, Chunk: 2, Chunks: []string{"i"}}},
			[]string{"i", "b", "C"}, "",
		},
		{"insert and replace the same chunk", []ChunkEdit{{Op: EditReplace, Chunk: 2, Chunks: []string{"B"}}, {Op: EditInsert, Chunk: 2, Chunks: []string{"i"}}}, []string{"a", "i", "B", "c"}, ""},
		{"no edits", nil, nil, "no edits"},
		{"out of range", []ChunkEdit{{Op: EditDelete, Chunk: 4}}, nil, "chunk 4 does not exist"},
		{"zero", []ChunkEdit{{Op: EditReplace, Chunk: 0, Chunks: []string{"x"}}}, nil, "chunk 0 does not exist"},
		{"append with number", []ChunkEdit{{Op: EditAppend, Chunk: 1, Chunks: []string{"x"}}}, nil, "append takes no chunk number"},
		{"unknown op", []ChunkEdit{{Op: "move", Chunk: 1}}, nil, "unknown operation"},
		{"delete with text", []ChunkEdit{{Op: EditDelete, Chunk: 1, Chunks: []string{"x"}}}, nil, "delete takes no text"},
		{"replace without text", []ChunkEdit{{Op: EditReplace, Chunk: 1}}, nil, "new text is missing"},
		{"twice", []ChunkEdit{{Op: EditReplace, Chunk: 1, Chunks: []string{"x"}}, {Op: EditDelete, Chunk: 1}}, nil, "already changed by a replace"},
		{"everything deleted", []ChunkEdit{{Op: EditDelete, Chunk: 1}, {Op: EditDelete, Chunk: 2}, {Op: EditDelete, Chunk: 3}}, nil, "deletes every chunk"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ApplyEdits(old, c.edits)
			if c.err != "" {
				if !errors.Is(err, ErrInvalidEdit) || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("err = %v, want %q", err, c.err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %q, %v; want %q", got, err, c.want)
			}
		})
	}
	if !reflect.DeepEqual(old, []string{"a", "b", "c"}) {
		t.Errorf("ApplyEdits changed its input: %q", old)
	}
}

// A patch leaves stored neighbours alone even where they meet mid-line (a long
// paragraph split at a sentence), and only breaks lines next to what it changed.
func TestApplyEdits_untouchedNeighboursStayExact(t *testing.T) {
	old := []string{"Erste Hälfte. ", "zweite Hälfte.\n", "# B\nText"}
	next, origin, err := applyEdits(old, []ChunkEdit{{Op: EditReplace, Chunk: 3, Chunks: []string{"# B\nNeu"}}})
	if err != nil {
		t.Fatal(err)
	}
	got := lineBreaksBetween(next, origin)
	want := []string{"Erste Hälfte. ", "zweite Hälfte.\n", "# B\nNeu"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	next, origin, err = applyEdits(old, []ChunkEdit{{Op: EditAppend, Chunks: []string{"# C\nMehr"}}})
	if err != nil {
		t.Fatal(err)
	}
	got = lineBreaksBetween(next, origin)
	want = []string{"Erste Hälfte. ", "zweite Hälfte.\n", "# B\nText\n", "# C\nMehr"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("append: got %q, want %q", got, want)
	}
}
