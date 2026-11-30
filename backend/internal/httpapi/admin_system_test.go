package httpapi

import "testing"

func TestDiskUsage(t *testing.T) {
	d, err := diskUsage(t.TempDir())
	if err != nil {
		t.Fatalf("diskUsage: %v", err)
	}
	if d.TotalBytes == 0 {
		t.Fatal("total must be > 0")
	}
	if d.UsedBytes > d.TotalBytes || d.AvailableBytes > d.TotalBytes {
		t.Errorf("used/available must not exceed total: %+v", d)
	}
	if d.UsedBytes+d.AvailableBytes > d.TotalBytes {
		t.Errorf("used + available must not exceed total: %+v", d)
	}
}

func TestDiskUsage_MissingPath(t *testing.T) {
	if _, err := diskUsage("/definitely/not/here"); err == nil {
		t.Error("a missing path must be an error, not zeros")
	}
}
