package chunk

import (
	"reflect"
	"strings"
	"testing"
)

func TestSplitMarked(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"no marker is one chunk", "Nur ein Absatz.\nZweite Zeile.", []string{"Nur ein Absatz.\nZweite Zeile."}},
		{"marker line is dropped, line ends stay with their chunk", "# A\nText a.\n<<<chunk>>>\n# B\nText b.", []string{"# A\nText a.\n", "# B\nText b."}},
		{"several markers", "a\n<<<chunk>>>\nb\n<<<chunk>>>\nc", []string{"a\n", "b\n", "c"}},
		{"spaces and CRLF around the marker", "a\r\n  <<<chunk>>>  \r\nb", []string{"a\r\n", "b"}},
		{"a marker inside a line is text", "see <<<chunk>>> here\nmore", []string{"see <<<chunk>>> here\nmore"}},
		{"marker at the start gives an empty first chunk", "<<<chunk>>>\na", []string{"", "a"}},
		{"two markers in a row give an empty chunk", "a\n<<<chunk>>>\n<<<chunk>>>\nb", []string{"a\n", "", "b"}},
		{"marker at the end gives an empty last chunk", "a\n<<<chunk>>>\n", []string{"a\n", ""}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := SplitMarked(c.text); !reflect.DeepEqual(got, c.want) {
				t.Errorf("SplitMarked(%q) = %q, want %q", c.text, got, c.want)
			}
		})
	}
}

func TestHasMarker(t *testing.T) {
	if !HasMarker("a\n<<<chunk>>>\nb") || !HasMarker("<<<chunk>>>") {
		t.Error("marker line not found")
	}
	if HasMarker("a <<<chunk>>> b") || HasMarker("<<<chunk>>>x") || HasMarker("") {
		t.Error("text that is not a marker line counted as one")
	}
}

// TestAssembleThenValidate: whatever form the split came in, the text Assemble puts
// together passes ValidateChunks with the chunks it returns — a final line feed or
// leading blank line does not make an exact split fail — while the other rules (no
// empty chunk, the length limit) still apply.
func TestAssembleThenValidate(t *testing.T) {
	t.Run("chunks with outer whitespace", func(t *testing.T) {
		text, chunks := Assemble([]string{"\n# Kopf\nA.\n", "B.\n\n"})
		if text != "# Kopf\nA.\nB." {
			t.Fatalf("text = %q", text)
		}
		if err := ValidateChunks(text, chunks, 800); err != nil {
			t.Errorf("ValidateChunks: %v", err)
		}
	})
	t.Run("a marked text", func(t *testing.T) {
		text, chunks := Assemble(SplitMarked("Eins.\n<<<chunk>>>\nZwei.\n"))
		if text != "Eins.\nZwei." || !reflect.DeepEqual(chunks, []string{"Eins.\n", "Zwei."}) {
			t.Fatalf("text = %q, chunks = %q", text, chunks)
		}
		if err := ValidateChunks(text, chunks, 800); err != nil {
			t.Errorf("ValidateChunks: %v", err)
		}
	})
	t.Run("an empty chunk is still refused", func(t *testing.T) {
		text, chunks := Assemble(SplitMarked("a\n<<<chunk>>>\n<<<chunk>>>\nb"))
		if err := ValidateChunks(text, chunks, 800); err == nil || !strings.Contains(err.Error(), "chunk 2 is empty") {
			t.Errorf("err = %v, want chunk 2 empty", err)
		}
	})
	t.Run("the length limit still applies", func(t *testing.T) {
		text, chunks := Assemble(SplitMarked(strings.Repeat("x", 801) + "\n<<<chunk>>>\nshort"))
		if err := ValidateChunks(text, chunks, 800); err == nil || !strings.Contains(err.Error(), "chunk 1 has 802 characters") {
			t.Errorf("err = %v, want chunk 1 over the limit", err)
		}
	})
	t.Run("nothing", func(t *testing.T) {
		if text, chunks := Assemble(nil); text != "" || len(chunks) != 0 {
			t.Errorf("Assemble(nil) = %q, %q", text, chunks)
		}
	})
}
