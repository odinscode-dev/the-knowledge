package extract

import "testing"

func TestMeanConfidence(t *testing.T) {
	tsv := "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n" +
		"1\t1\t0\t0\t0\t0\t0\t0\t100\t100\t-1\t\n" +
		"5\t1\t1\t1\t1\t1\t0\t0\t10\t10\t90\tSäure\n" +
		"5\t1\t1\t1\t1\t2\t0\t0\t10\t10\t70\tBase\n" +
		"5\t1\t1\t1\t1\t3\t0\t0\t10\t10\t95\t \n"
	if got := meanConfidence(tsv); got != 80 {
		t.Errorf("got %v, want 80", got)
	}
	if got := meanConfidence(""); got != 0 {
		t.Errorf("empty: %v", got)
	}
}

func TestPageNumber(t *testing.T) {
	if pageNumber("/tmp/x/view-07.jpg") != 7 || pageNumber("/tmp/x/ocr12-12.png") != 12 {
		t.Error("page number not read")
	}
}
