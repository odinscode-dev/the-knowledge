package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/backup"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// The off-site target of the backups: where the
// backup container copies finished backups to, encrypted with a passphrase the
// admin holds. Admin only. Credentials go in and never come out: reads say
// whether a secret is set, not what it is. The copying itself is the backup
// container's job — these handlers only store the target and ask for a copy.

type targetJSON struct {
	Kind      string          `json:"kind"`
	Settings  backup.Settings `json:"settings"`
	Enabled   bool            `json:"enabled"`
	UpdatedAt time.Time       `json:"updated_at"`
}

type backupTargetResponse struct {
	// KeyAvailable is false when the deployment has no KS_SECRETS_KEY: a target
	// cannot be stored then, and the dashboard says how to fix that.
	KeyAvailable bool        `json:"key_available"`
	Target       *targetJSON `json:"target"`
}

type backupTargetBody struct {
	Kind     string          `json:"kind"`
	Settings backup.Settings `json:"settings"`
	Secrets  backup.Secrets  `json:"secrets"`
	Enabled  bool            `json:"enabled"`
}

// adminCaller answers 401/403/500 itself and reports whether the caller is an
// admin and may go on.
func adminCaller(w http.ResponseWriter, r *http.Request, database *db.DB, logger *slog.Logger) (*auth.Principal, bool) {
	p, ok := principalFrom(r.Context())
	if !ok {
		unauthorized(w)
		return nil, false
	}
	isAdmin, err := callerIsAdmin(r.Context(), database, p.ClaimsJSON)
	if err != nil {
		logger.Error("admin check failed", "err", err)
		writeError(w, http.StatusInternalServerError, errInternal)
		return nil, false
	}
	if !isAdmin {
		writeError(w, http.StatusForbidden, errAdminOnly)
		return nil, false
	}
	return p, true
}

func backupTargetGetHandler(database *db.DB, box *backup.SecretBox, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminCaller(w, r, database, logger); !ok {
			return
		}
		pub, err := backup.LoadPublic(r.Context(), database.Pool())
		if err != nil {
			logger.Error("reading the backup target failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		resp := backupTargetResponse{KeyAvailable: box != nil}
		if pub != nil {
			resp.Target = &targetJSON{Kind: pub.Kind, Settings: pub.Settings, Enabled: pub.Enabled, UpdatedAt: pub.UpdatedAt}
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

// mergeSecrets combines what the admin sent with what is stored: a field left
// blank keeps its stored value, so editing the endpoint does not mean typing
// the keys again. The encryption passphrase can only be set once — copies
// already made could not be read with a new one.
func mergeSecrets(kind string, in, old backup.Secrets) (backup.Secrets, error) {
	out := backup.Secrets{CryptPassphrase: old.CryptPassphrase}
	switch {
	case old.CryptPassphrase == "":
		out.CryptPassphrase = in.CryptPassphrase
	case in.CryptPassphrase != "" && in.CryptPassphrase != old.CryptPassphrase:
		return out, newError(errPassphraseImmutable)
	}
	switch kind {
	case backup.KindS3:
		out.AccessKey, out.SecretKey = keepIfBlank(in.AccessKey, old.AccessKey), keepIfBlank(in.SecretKey, old.SecretKey)
	case backup.KindSFTP:
		if in.Password == "" && in.PrivateKey == "" {
			out.Password, out.PrivateKey = old.Password, old.PrivateKey
		} else {
			out.Password, out.PrivateKey = in.Password, in.PrivateKey
		}
	}
	return out, nil
}

func keepIfBlank(v, old string) string {
	if v == "" {
		return old
	}
	return v
}

func backupTargetPutHandler(database *db.DB, box *backup.SecretBox, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := adminCaller(w, r, database, logger)
		if !ok {
			return
		}
		if box == nil {
			writeError(w, http.StatusConflict, errSecretsKeyMissing)
			return
		}
		var body backupTargetBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<17))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		pool := database.Pool()
		old, err := backup.LoadTarget(r.Context(), pool, box)
		if err != nil {
			logger.Error("reading the stored backup target failed", "err", err)
			writeErrorText(w, http.StatusConflict, errTargetUnreadable, err.Error())
			return
		}
		var oldSecrets backup.Secrets
		if old != nil {
			oldSecrets = old.Secrets
		}
		secrets, err := mergeSecrets(body.Kind, body.Secrets, oldSecrets)
		if err != nil {
			writeFailure(w, http.StatusBadRequest, err)
			return
		}
		t := backup.Target{Kind: body.Kind, Settings: body.Settings, Secrets: secrets, Enabled: body.Enabled}
		if err := t.Normalize(); err != nil {
			var invalid *backup.ValidationError
			if errors.As(err, &invalid) {
				writeBackupValidation(w, invalid)
				return
			}
			logger.Error("normalizing the backup target failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}

		tx, err := pool.Begin(r.Context())
		if err != nil {
			logger.Error("begin failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		action := "create"
		if old != nil {
			action = "update"
		}
		if err := backup.SaveTarget(r.Context(), tx, box, t); err != nil {
			logger.Error("saving the backup target failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		// Never a secret in the audit trail: what kind of target and where.
		if err := auditEventAs(r.Context(), tx, p.ClaimsJSON, "backup_target", "", action, map[string]any{
			"kind": t.Kind, "target": t.Label(), "enabled": t.Enabled,
		}); err != nil {
			logger.Error("auditing the backup target failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			logger.Error("commit failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, backupTargetResponse{KeyAvailable: true, Target: &targetJSON{
			Kind: t.Kind, Settings: t.Settings, Enabled: t.Enabled, UpdatedAt: time.Now().UTC(),
		}})
	}
}

func backupTargetDeleteHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := adminCaller(w, r, database, logger)
		if !ok {
			return
		}
		pool := database.Pool()
		pub, err := backup.LoadPublic(r.Context(), pool)
		if err != nil {
			logger.Error("reading the backup target failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if pub == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		tx, err := pool.Begin(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		if err := backup.DeleteTarget(r.Context(), tx); err != nil {
			logger.Error("deleting the backup target failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if err := auditEventAs(r.Context(), tx, p.ClaimsJSON, "backup_target", "", "delete", map[string]any{
			"kind": pub.Kind, "target": backup.Target{Kind: pub.Kind, Settings: pub.Settings}.Label(),
		}); err != nil {
			logger.Error("auditing the backup target failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// backupTargetSyncHandler asks the backup container to copy now ("Copy now" in
// the dashboard). The container notices within seconds; the result shows up in
// the backups tile.
func backupTargetSyncHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminCaller(w, r, database, logger); !ok {
			return
		}
		requested, err := backup.RequestSync(r.Context(), database.Pool())
		if err != nil {
			logger.Error("requesting an off-site copy failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if !requested {
			writeError(w, http.StatusConflict, errOffsiteNoTarget)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}
}
