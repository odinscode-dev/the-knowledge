# Measuring text recognition of the scan import

Synthetic test pages with known text (a textbook page with formulas and a table, a
worksheet), each clean, as a tilted unevenly lit phone photo, and stored sideways with
an EXIF orientation. They run through the real pipeline (`internal/extract` ScanPages,
then `internal/scanimport` FixFormulas) in a container with the same tesseract as the
backend image, and `score.py` reports character error rate and formula hits.

```bash
cd scripts/ocr-eval
docker build -t tk-ocr-test .
python3 -I gen.py                       # writes the pages and truth.json
mkdir -p pages && cp *.png *.jpg pages/
(cd ../../backend && CGO_ENABLED=0 go test -c -o ../scripts/ocr-eval/extract.test ./internal/extract)
docker run --rm -v "$PWD":/w -e KS_OCR_EVAL_DIR=/w/pages tk-ocr-test /w/extract.test -test.run TestOCREval
(cd ../../backend && KS_OCR_EVAL_DIR=$OLDPWD/pages go test -count=1 -run TestFormulaEval ./internal/scanimport)
python3 -I score.py
```

Real pages work the same way: put them into `pages/` and compare the `.go.txt` and
`.fixed.txt` files with the original by eye (score.py needs a truth).

Result of 2026-11-28 (tesseract 5.3.0, deu+eng):

| Page | before | upright + retry | + formula correction |
|---|---|---|---|
| book, clean | 7.1 %, 4/12 | 7.1 %, 4/12 | 6.4 %, 7/12 |
| book, photo | 9.6 %, 4/12 | 9.6 %, 4/12 | 8.3 %, 8/12 |
| book, sideways | 81.4 %, 0/12 | 8.8 %, 2/12 | 8.3 %, 3/12 |
| worksheet, clean | 9.6 %, 3/6 | 9.6 %, 3/6 | 9.1 %, 4/6 |
| worksheet, photo | 8.9 %, 1/6 | 8.9 %, 1/6 | 8.1 %, 3/6 |
| worksheet, sideways | 87.3 %, 0/6 | 9.8 %, 0/6 | 9.3 %, 1/6 |

Tried and not taken: German model only (umlauts not better, formulas worse); always
thresholding (slightly worse on good pages); tesseract's page segmentation mode 4 and
orientation detection (no gain once EXIF is applied). Tables are flattened into lines
by tesseract whatever the setting; the agent rebuilds them from the page picture.
