package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// backupsHandler serves GET /api/v1/admin/backups — admin or supervisor. It reads the
// backup directory the backup container writes (mounted read-only) and reports
// whether backups are running, when the last one succeeded and what is on
// disk. It never returns backup contents, and nothing here can start, change or
// delete a backup.
func backupsHandler(database *db.DB, backupDir string, logger *slog.Logger) http.HandlerFunc {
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
		ov, err := backupOverview(r.Context(), database, backupDir)
		if err != nil {
			logger.Error("backup overview failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, ov)
	}
}

// backupOverview is what the backup container reports plus the state of the
// off-site target (shared by the REST endpoint and the MCP tool).
func backupOverview(ctx context.Context, database *db.DB, backupDir string) (backup.Overview, error) {
	now := time.Now()
	ov, err := backup.BuildOverview(backupDir, now, backup.DefaultStaleAfter)
	if err != nil {
		return ov, err
	}
	// The off-site target is configured in the database; how its copies are
	// doing comes from the container's status file (already in ov).
	pub, err := backup.LoadPublic(ctx, database.Pool())
	if err != nil {
		return ov, err
	}
	ov.ApplyTarget(pub, now, backup.DefaultStaleAfter)
	return ov, nil
}
