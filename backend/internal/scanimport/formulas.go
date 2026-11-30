package scanimport

import (
	"regexp"
	"strings"
	"unicode"
)

// Chemical formulas after text recognition. Printed formulas have their counts set
// small and low, and recognition gets them wrong in the same few ways: a zero for
// the letter O (H20, S04, C02), a comma for a small 2 (H,O), "s" or "ı" for a small 4,
// an apostrophe or star for a charge, and ">" or a dash for the reaction arrow.
// FixFormulas repairs exactly these, and only where the repaired word is a valid
// formula, so ordinary words are never touched. What it cannot know (a lost index,
// a charge) the agent checks against the page picture; HasFormulas says where.

// elements recognized in formulas (the ones of school and laboratory chemistry).
var elements = map[string]bool{}

func init() {
	for _, e := range strings.Fields("H He Li Be B C N O F Ne Na Mg Al Si P S Cl Ar K Ca Ti Cr Mn Fe Co Ni Cu Zn " +
		"As Se Br Ag Sn Sb I Ba Pt Au Hg Pb Bi") {
		elements[e] = true
	}
}

// formulaGroups parses s as a formula (element symbols each with an optional count,
// an optional charge at the end) and returns how many element symbols it has, or 0
// when s is no formula.
func formulaGroups(s string) int {
	s = strings.TrimRight(s, "+-")
	groups := 0
	for i := 0; i < len(s); {
		if i+2 <= len(s) && elements[s[i:i+2]] && unicode.IsLower(rune(s[i+1])) {
			i += 2
		} else if elements[s[i:i+1]] {
			i++
		} else {
			return 0
		}
		groups++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	return groups
}

func hasDigit(s string) bool { return strings.ContainsAny(s, "0123456789") }

// isFormula: at least two element symbols and a count, e.g. H2O, NaOH counts only
// with a digit somewhere (so "NaOH" stays a word-like formula and is not needed).
func isFormula(s string) bool { return formulaGroups(s) >= 2 && hasDigit(s) }

var (
	candidateRE = regexp.MustCompile(`[A-Z][A-Za-z0-9,ı]*[*’'+]?`)
	arrowRE     = regexp.MustCompile(` (?:>|->|=>|—|–|-) `)
	molRE       = regexp.MustCompile(`\bmo[V)|]/L\b`)
)

// fixToken repairs one word the way recognition breaks formulas; the result is only
// used when it is a formula.
func fixToken(t string) string {
	r := []rune(strings.ReplaceAll(t, "ı", "4"))
	isLetter := func(i int) bool { return i >= 0 && i < len(r) && unicode.IsLetter(r[i]) }
	isDigit := func(i int) bool { return i >= 0 && i < len(r) && unicode.IsDigit(r[i]) }
	for i := range r {
		switch r[i] {
		case ',':
			// H,O / H,SO4: a small 2 read as a comma.
			if isLetter(i-1) && (isDigit(i+1) || (i+1 < len(r) && (r[i+1] == 'O' || r[i+1] == '0' || unicode.IsUpper(r[i+1])))) {
				r[i] = '2'
			}
		}
	}
	for i := range r {
		if r[i] != '0' {
			continue
		}
		next := i + 1
		atEnd := next >= len(r) || !(unicode.IsLetter(r[next]) || unicode.IsDigit(r[next])) || unicode.IsUpper(r[next])
		switch {
		case isLetter(i-1) && (atEnd || isDigit(next) || (next < len(r) && r[next] == 's')):
			r[i] = 'O' // S04, C02, N0
		case isDigit(i-1) && strings.ContainsRune("234", r[i-1]) && isLetter(i-2) && atEnd:
			r[i] = 'O' // H20, Na20
		}
	}
	s := string(r)
	if strings.HasSuffix(s, "Os") {
		s = strings.TrimSuffix(s, "s") + "4" // SOs: a small 4
	}
	if n := len(s); n > 0 && strings.ContainsAny(s[n-1:], "*'") {
		s = s[:n-1] + "+"
	}
	s = strings.ReplaceAll(s, "’", "+")
	return s
}

// FixFormulas repairs recognition errors in chemical formulas and reaction arrows.
func FixFormulas(text string) string {
	text = molRE.ReplaceAllString(text, "mol/L")
	text = candidateRE.ReplaceAllStringFunc(text, func(tok string) string {
		trail := ""
		for strings.HasSuffix(tok, ",") {
			tok, trail = tok[:len(tok)-1], ","+trail
		}
		fixed := fixToken(tok)
		if fixed != tok && isFormula(fixed) {
			return fixed + trail
		}
		return tok + trail
	})
	lines := strings.Split(text, "\n")
	for li, line := range lines {
		locs := arrowRE.FindAllStringIndex(line, -1)
		for k := len(locs) - 1; k >= 0; k-- {
			a, b := locs[k][0], locs[k][1]
			left := lastWord(line[:a])
			right := firstFormulaWord(line[b:])
			if formulaGroups(strings.Trim(left, "()")) >= 2 && formulaGroups(right) >= 2 {
				line = line[:a] + " → " + line[b:]
			}
		}
		lines[li] = line
	}
	return strings.Join(lines, "\n")
}

func lastWord(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

// firstFormulaWord is the first word after an arrow, past a count ("2 H2O").
func firstFormulaWord(s string) string {
	f := strings.Fields(s)
	if len(f) > 1 && strings.Trim(f[0], "0123456789") == "" {
		return f[1]
	}
	if len(f) > 0 {
		return f[0]
	}
	return ""
}

// HasFormulas says whether a page holds chemical formulas or reaction equations,
// whose small counts and charges the agent should compare with the page picture.
func HasFormulas(text string) bool {
	if strings.Contains(text, "→") {
		return true
	}
	for _, tok := range candidateRE.FindAllString(text, -1) {
		if isFormula(strings.TrimRight(tok, ",")) {
			return true
		}
	}
	return false
}
