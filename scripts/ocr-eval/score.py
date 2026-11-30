"""Compares what the scan pipeline read with the truth: character error rate and
how many of the checked formulas came out exactly. Reads truth.json and
pages/<name>.go.txt (recognition) and pages/<name>.fixed.txt (after the formula
correction), as written by the Go eval tests (see README.md)."""
import json
import re
import sys

SUB = str.maketrans({"₀": "0", "₁": "1", "₂": "2", "₃": "3", "₄": "4", "⁺": "+", "⁻": "-"})
FORMULAS = {
    "book": ["H3O+", "OH-", "HCl + NaOH", "NaCl + H2O", "H2SO4", "c(H2SO4) = 0,1 mol/L", "Na2SO4",
             "NH3", "CH3COOH", "pH 3,1", "pH 8,2 – 10,0", "→"],
    "worksheet": ["M(H2SO4) = 98 g/mol", "c = 0,5 mol/L", "CaCO3 + 2 HCl", "CaCl2 + CO2 + H2O", "4,9 g", "→"],
}


def norm(s):
    s = s.translate(SUB).replace("|", " ")
    s = re.sub(r"(\w)-\n(\w)", r"\1\2", s)
    return re.sub(r"\s+", " ", s).strip()


def lev(a, b):
    prev = list(range(len(b) + 1))
    for i, ca in enumerate(a, 1):
        cur = [i]
        for j, cb in enumerate(b, 1):
            cur.append(min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + (ca != cb)))
        prev = cur
    return prev[-1]


def main(base):
    truth = json.load(open(f"{base}/truth.json"))
    for doc in ("book", "worksheet"):
        t = norm(truth[doc])
        for kind in ("clean", "photo", "sideways"):
            name = f"{doc}_{kind}"
            cells = []
            for suffix in ("go", "fixed"):
                conf, text = open(f"{base}/pages/{name}.{suffix}.txt").read().split("\n", 1)
                o = norm(text)
                hits = sum(1 for f in FORMULAS[doc] if f in o)
                cells.append(f"{lev(t, o) / len(t) * 100:5.1f}% {hits}/{len(FORMULAS[doc])}")
            print(f"{name:20} read {cells[0]:14} corrected {cells[1]:14} confidence {float(conf):.0f}")


if __name__ == "__main__":
    main(sys.argv[1] if len(sys.argv) > 1 else ".")
