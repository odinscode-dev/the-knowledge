// Admin system overview: how full the disk is and
// how much of it the app itself accounts for. Read-only and admin-or-supervisor — the
// numbers describe the installation, not any one person's data.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"syscall"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/latency"
)

// diskPath is what the backend measures. Inside the container "/" is an
// overlay whose statfs reports the host filesystem docker keeps its images and
// volumes on — the disk that actually fills up when the database or the
// document store grows.
const diskPath = "/"

type diskStats struct {
	TotalBytes     uint64 `json:"total_bytes"`
	UsedBytes      uint64 `json:"used_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
}

// diskUsage reads filesystem usage the way df does: used = everything not
// free, available = what an unprivileged process may still allocate (root's
// reserved blocks count as used, not available).
func diskUsage(path string) (diskStats, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return diskStats{}, err
	}
	bsize := uint64(st.Bsize)
	return diskStats{
		TotalBytes:     uint64(st.Blocks) * bsize,
		UsedBytes:      (uint64(st.Blocks) - uint64(st.Bfree)) * bsize,
		AvailableBytes: uint64(st.Bavail) * bsize,
	}, nil
}

type databaseStats struct {
	SizeBytes int64 `json:"size_bytes"`
}

type storageStats struct {
	FileCount int64 `json:"file_count"`
	SizeBytes int64 `json:"size_bytes"`
}

// systemOverview is the response. Each figure stands alone: one that cannot be
// read is null and logged, it does not blank the others.
type systemOverview struct {
	Disk     *diskStats     `json:"disk"`
	Database *databaseStats `json:"database"`
	Storage  *storageStats  `json:"storage"`
	// Latency: recent durations of every MCP tool and of the search and indexing
	// phases in this server process, slowest median first.
	Latency []latency.Stat `json:"latency"`
}

// systemOverviewHandler serves GET /api/v1/admin/system — admin or supervisor.
func systemOverviewHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		canSee, err := callerCanSeeAll(r.Context(), database, principal.ClaimsJSON)
		if err != nil {
			logger.Error("admin check failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if !canSee {
			writeError(w, http.StatusForbidden, errStaffOnly)
			return
		}

		writeJSON(w, http.StatusOK, systemOverviewData(r.Context(), database, logger))
	}
}

// databaseSize is the on-disk size of the app's Postgres database. Runs on the
// privileged pool: the figure is installation-wide, not RLS-scoped.
func databaseSize(ctx context.Context, database *db.DB) (databaseStats, error) {
	var s databaseStats
	err := database.Pool().QueryRow(ctx, `select pg_database_size(current_database())`).Scan(&s.SizeBytes)
	return s, err
}

// storageSize sums the stored originals and attachments (Supabase Storage
// keeps each object's size in its metadata).
func storageSize(ctx context.Context, database *db.DB) (storageStats, error) {
	var s storageStats
	err := database.Pool().QueryRow(ctx, `select file_count, size_bytes from knowledge.storage_usage()`).
		Scan(&s.FileCount, &s.SizeBytes)
	return s, err
}

// systemOverviewData measures disk, database and storage; a figure that cannot
// be read is null and logged (shared by the REST endpoint and the MCP tool).
func systemOverviewData(ctx context.Context, database *db.DB, logger *slog.Logger) systemOverview {
	var out systemOverview
	if d, err := diskUsage(diskPath); err != nil {
		logger.Error("disk usage failed", "path", diskPath, "err", err)
	} else {
		out.Disk = &d
	}
	if s, err := databaseSize(ctx, database); err != nil {
		logger.Error("database size failed", "err", err)
	} else {
		out.Database = &s
	}
	if s, err := storageSize(ctx, database); err != nil {
		logger.Error("storage size failed", "err", err)
	} else {
		out.Storage = &s
	}
	out.Latency = latency.Default.Snapshot()
	return out
}
