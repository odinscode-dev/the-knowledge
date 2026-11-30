package scanimport

import "testing"

func TestFixFormulas(t *testing.T) {
	cases := map[string]string{
		"HCl + NaOH > NaCl + H20":                     "HCl + NaOH → NaCl + H2O",
		"mit c(H2S04) = 0,1 moV/L gilt":               "mit c(H2SO4) = 0,1 mol/L gilt",
		"n(NaOH) = 2° n(H2S0s).":                      "n(NaOH) = 2° n(H2SO4).",
		"H2SO4 + 2 NaOH — Na2S04 + 2 H20":             "H2SO4 + 2 NaOH → Na2SO4 + 2 H2O",
		"Kohlenstoffdioxid C02 und Wasser H,O.":       "Kohlenstoffdioxid CO2 und Wasser H2O.",
		"die Oxonium-Ionen H30* mit":                  "die Oxonium-Ionen H3O+ mit",
		"CaCO3 + 2 HCl - CaCl2 + CO2 + H2O":           "CaCO3 + 2 HCl → CaCl2 + CO2 + H2O",
		"Säure - Base und pH 6,0 - 7,6 bleiben":       "Säure - Base und pH 6,0 - 7,6 bleiben",
		"Im Jahr 2020 kostete das 10 Euro, Seite 20.": "Im Jahr 2020 kostete das 10 Euro, Seite 20.",
		"Decan C10H22 bleibt":                         "Decan C10H22 bleibt",
	}
	for in, want := range cases {
		if got := FixFormulas(in); got != want {
			t.Errorf("%q:\n got  %q\n want %q", in, got, want)
		}
	}
}

func TestHasFormulas(t *testing.T) {
	if !HasFormulas("Schwefelsäure H2SO4 reagiert") || !HasFormulas("A → B") {
		t.Error("formula not found")
	}
	if HasFormulas("Ein Text ohne Formel, Seite 18, Kapitel 3.") {
		t.Error("formula found in plain text")
	}
}
