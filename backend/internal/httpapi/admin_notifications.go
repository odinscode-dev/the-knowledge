package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/notify"
)

// The channels the engine tells about problems, a webhook and e-mail. Admin only.
// The URL and the signing secret go in and never come out: Slack and Mattermost put
// the key into the URL, so a read says where the messages go (scheme and host) and
// whether a signing secret is set, nothing more. The e-mail channel shows its server, port,
// sender and recipients (none of that is secret) and whether a password is set; the password
// goes in and never comes out. The engine itself runs in
// internal/notify; these handlers store the settings, send a test message and show the
// last sends.

type notificationsResponse struct {
	// KeyAvailable is false when the deployment has no KS_SECRETS_KEY: the webhook
	// cannot be stored then, and the dashboard says how to fix that.
	KeyAvailable bool           `json:"key_available"`
	Events       []string       `json:"events"`
	Webhook      *webhookJSON   `json:"webhook"`
	Email        *emailJSON     `json:"email"`
	Defaults     notifyDefaults `json:"defaults"`
	Limits       notifyLimits   `json:"limits"`
}

type notifyDefaults struct {
	ApprovalsAfterHours int `json:"approvals_after_hours"`
	ExpiringWithinDays  int `json:"expiring_within_days"`
}

type notifyLimits struct {
	MaxApprovalsAfterHours int `json:"max_approvals_after_hours"`
	MaxExpiringWithinDays  int `json:"max_expiring_within_days"`
}

type webhookJSON struct {
	// Target is scheme and host of the URL, never the path or query.
	Target           string          `json:"target"`
	HasSigningSecret bool            `json:"has_signing_secret"`
	Enabled          bool            `json:"enabled"`
	Settings         notify.Settings `json:"settings"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

// emailJSON is the e-mail channel as the dashboard sees it: everything but the password.
type emailJSON struct {
	Host        string          `json:"host"`
	Port        int             `json:"port"`
	Security    string          `json:"security"`
	Username    string          `json:"username"`
	From        string          `json:"from"`
	To          []string        `json:"to"`
	HasPassword bool            `json:"has_password"`
	Enabled     bool            `json:"enabled"`
	Settings    notify.Settings `json:"settings"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// emailBody is what the dashboard sends for the e-mail channel.
type emailBody struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"`
	Username string `json:"username"`
	// Password left empty keeps the stored one; RemovePassword drops it.
	Password       string          `json:"password"`
	RemovePassword bool            `json:"remove_password"`
	From           string          `json:"from"`
	To             []string        `json:"to"`
	Enabled        bool            `json:"enabled"`
	Settings       notify.Settings `json:"settings"`
}

type webhookBody struct {
	// URL left empty on an edit keeps the stored one.
	URL string `json:"url"`
	// SigningSecret left empty keeps the stored one; RemoveSigningSecret drops it.
	SigningSecret       string          `json:"signing_secret"`
	RemoveSigningSecret bool            `json:"remove_signing_secret"`
	Enabled             bool            `json:"enabled"`
	Settings            notify.Settings `json:"settings"`
}

type notificationTestResult struct {
	OK     bool   `json:"ok"`
	Status int    `json:"status,omitempty"`
	Detail string `json:"detail,omitempty"`
}

func notificationsView(box *backup.SecretBox, ch *notify.Channel, updated time.Time) notificationsResponse {
	resp := notificationsResponse{
		KeyAvailable: box != nil,
		Events:       notify.Events,
		Defaults:     notifyDefaults{ApprovalsAfterHours: notify.DefaultApprovalsAfterHours, ExpiringWithinDays: notify.DefaultExpiringWithinDays},
		Limits:       notifyLimits{MaxApprovalsAfterHours: notify.MaxApprovalsAfterHours, MaxExpiringWithinDays: notify.MaxExpiringWithinDays},
	}
	if ch != nil {
		resp.Webhook = &webhookJSON{
			Target:           notify.Label(ch.Secrets.URL),
			HasSigningSecret: ch.Secrets.SigningSecret != "",
			Enabled:          ch.Enabled,
			Settings:         ch.Settings,
			UpdatedAt:        updated,
		}
	}
	return resp
}

// emailView is the dashboard's view of a stored e-mail channel; nil when it has no server.
func emailView(pub *notify.PublicChannel) *emailJSON {
	if pub == nil || pub.Settings.Mail == nil {
		return nil
	}
	m := pub.Settings.Mail
	settings := pub.Settings
	settings.Mail = nil
	return &emailJSON{
		Host: m.Host, Port: m.Port, Security: m.Security, Username: m.Username, From: m.From, To: m.To,
		HasPassword: pub.HasSecret, Enabled: pub.Enabled, Settings: settings, UpdatedAt: pub.UpdatedAt,
	}
}

func notificationsGetHandler(database *db.DB, box *backup.SecretBox, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminCaller(w, r, database, logger); !ok {
			return
		}
		pool := database.Pool()
		hook, err := notify.LoadPublic(r.Context(), pool, box, notify.KindWebhook)
		if err != nil {
			logger.Error("reading the webhook failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		mail, err := notify.LoadPublic(r.Context(), pool, box, notify.KindEmail)
		if err != nil {
			logger.Error("reading the e-mail channel failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		resp := notificationsView(box, nil, time.Time{})
		if hook != nil {
			resp.Webhook = &webhookJSON{Target: hook.Target, HasSigningSecret: hook.HasSecret, Enabled: hook.Enabled, Settings: hook.Settings, UpdatedAt: hook.UpdatedAt}
		}
		resp.Email = emailView(mail)
		writeJSON(w, http.StatusOK, resp)
	}
}

func notificationsPutHandler(database *db.DB, box *backup.SecretBox, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := adminCaller(w, r, database, logger)
		if !ok {
			return
		}
		if box == nil {
			writeError(w, http.StatusConflict, errSecretsKeyMissing)
			return
		}
		var body webhookBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		pool := database.Pool()
		old, err := notify.LoadChannel(r.Context(), pool, box, notify.KindWebhook)
		if err != nil {
			logger.Error("reading the stored webhook failed", "err", err)
			writeError(w, http.StatusConflict, errNotifyUnreadable)
			return
		}
		ch := notify.Channel{Kind: notify.KindWebhook, Enabled: body.Enabled, Settings: body.Settings}
		ch.Secrets.URL, ch.Secrets.SigningSecret = body.URL, body.SigningSecret
		if old != nil {
			ch.Secrets.URL = keepIfBlank(body.URL, old.Secrets.URL)
			ch.Secrets.SigningSecret = keepIfBlank(body.SigningSecret, old.Secrets.SigningSecret)
		}
		if body.RemoveSigningSecret && body.SigningSecret == "" {
			ch.Secrets.SigningSecret = ""
		}
		if err := ch.Normalize(); err != nil {
			writeNotifyValidation(w, err, logger)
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
		if err := notify.SaveChannel(r.Context(), tx, box, ch); err != nil {
			logger.Error("saving the webhook failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		// Never a secret in the audit trail: where, which events, on or off.
		if err := auditEventAs(r.Context(), tx, p.ClaimsJSON, "notification_channel", "", action, map[string]any{
			"kind": notify.KindWebhook, "target": notify.Label(ch.Secrets.URL), "enabled": ch.Enabled, "events": ch.Settings.Events,
		}); err != nil {
			logger.Error("auditing the webhook failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			logger.Error("commit failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, notificationsView(box, &ch, time.Now().UTC()))
	}
}

// writeNotifyValidation answers a refused webhook setting as a coded 400.
func writeNotifyValidation(w http.ResponseWriter, err error, logger *slog.Logger) {
	switch {
	case errors.Is(err, notify.ErrURLRequired):
		writeError(w, http.StatusBadRequest, errNotifyURLRequired)
	case errors.Is(err, notify.ErrURLInvalid):
		writeError(w, http.StatusBadRequest, errNotifyURLInvalid)
	case errors.Is(err, notify.ErrEventUnknown):
		writeError(w, http.StatusBadRequest, errNotifyEventUnknown)
	case errors.Is(err, notify.ErrThresholdOver):
		writeError(w, http.StatusBadRequest, errNotifyThreshold)
	case errors.Is(err, notify.ErrMailHostRequired):
		writeError(w, http.StatusBadRequest, errNotifyMailHost)
	case errors.Is(err, notify.ErrMailPortInvalid):
		writeError(w, http.StatusBadRequest, errNotifyMailPort)
	case errors.Is(err, notify.ErrMailSecurity):
		writeError(w, http.StatusBadRequest, errNotifyMailSecurity)
	case errors.Is(err, notify.ErrMailFromInvalid):
		writeError(w, http.StatusBadRequest, errNotifyMailFrom)
	case errors.Is(err, notify.ErrMailToInvalid):
		writeError(w, http.StatusBadRequest, errNotifyMailTo)
	case errors.Is(err, notify.ErrMailInsecureAuth):
		writeError(w, http.StatusBadRequest, errNotifyMailInsecureAuth)
	default:
		logger.Error("normalizing the webhook failed", "err", err)
		writeError(w, http.StatusInternalServerError, errInternal)
	}
}

func notificationsDeleteHandler(database *db.DB, box *backup.SecretBox, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := adminCaller(w, r, database, logger)
		if !ok {
			return
		}
		pool := database.Pool()
		pub, err := notify.LoadPublic(r.Context(), pool, box, notify.KindWebhook)
		if err != nil {
			logger.Error("reading the webhook failed", "err", err)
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
		if err := notify.DeleteChannel(r.Context(), tx, notify.KindWebhook); err != nil {
			logger.Error("deleting the webhook failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if err := auditEventAs(r.Context(), tx, p.ClaimsJSON, "notification_channel", "", "delete", map[string]any{
			"kind": notify.KindWebhook, "target": pub.Target,
		}); err != nil {
			logger.Error("auditing the webhook failed", "err", err)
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

// notificationsTestHandler sends a test message to the stored webhook, switched on or
// not, and answers with how it went. The call itself succeeds either way (200): the
// result says whether the receiver accepted the message.
func notificationsTestHandler(database *db.DB, box *backup.SecretBox, engine *notify.Engine, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminCaller(w, r, database, logger); !ok {
			return
		}
		if box == nil {
			writeError(w, http.StatusConflict, errSecretsKeyMissing)
			return
		}
		ch, err := notify.LoadChannel(r.Context(), database.Pool(), box, notify.KindWebhook)
		if err != nil {
			logger.Error("reading the stored webhook failed", "err", err)
			writeError(w, http.StatusConflict, errNotifyUnreadable)
			return
		}
		if ch == nil {
			writeError(w, http.StatusConflict, errNotifyNoChannel)
			return
		}
		res := engine.SendTest(r.Context(), *ch)
		writeJSON(w, http.StatusOK, notificationTestResult{OK: res.OK(), Status: res.Status, Detail: res.Detail})
	}
}

func notificationsLogHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminCaller(w, r, database, logger); !ok {
			return
		}
		entries, err := notify.ListLog(r.Context(), database.Pool(), 50)
		if err != nil {
			logger.Error("reading the notification log failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
	}
}

// emailPutHandler stores the e-mail channel. The password is sealed with the key; the rest
// is shown again when the admin edits the channel.
func emailPutHandler(database *db.DB, box *backup.SecretBox, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := adminCaller(w, r, database, logger)
		if !ok {
			return
		}
		if box == nil {
			writeError(w, http.StatusConflict, errSecretsKeyMissing)
			return
		}
		var body emailBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		pool := database.Pool()
		old, err := notify.LoadChannel(r.Context(), pool, box, notify.KindEmail)
		if err != nil {
			logger.Error("reading the stored e-mail channel failed", "err", err)
			writeError(w, http.StatusConflict, errNotifyUnreadable)
			return
		}
		ch := notify.Channel{Kind: notify.KindEmail, Enabled: body.Enabled, Settings: body.Settings}
		ch.Settings.Mail = &notify.MailSettings{
			Host: body.Host, Port: body.Port, Security: body.Security, Username: body.Username, From: body.From, To: body.To,
		}
		ch.Secrets.SMTPPassword = body.Password
		if old != nil {
			ch.Secrets.SMTPPassword = keepIfBlank(body.Password, old.Secrets.SMTPPassword)
		}
		if body.RemovePassword && body.Password == "" {
			ch.Secrets.SMTPPassword = ""
		}
		if err := ch.Normalize(); err != nil {
			writeNotifyValidation(w, err, logger)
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
		if err := notify.SaveChannel(r.Context(), tx, box, ch); err != nil {
			logger.Error("saving the e-mail channel failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		// Never the password or the recipients in the audit trail: where, how many, which events.
		if err := auditEventAs(r.Context(), tx, p.ClaimsJSON, "notification_channel", "", action, map[string]any{
			"kind": notify.KindEmail, "target": ch.Settings.Mail.Host, "recipients": len(ch.Settings.Mail.To),
			"enabled": ch.Enabled, "events": ch.Settings.Events,
		}); err != nil {
			logger.Error("auditing the e-mail channel failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			logger.Error("commit failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		pub := &notify.PublicChannel{Kind: notify.KindEmail, Settings: ch.Settings, Enabled: ch.Enabled, UpdatedAt: time.Now().UTC(), HasSecret: ch.Secrets.SMTPPassword != ""}
		resp := notificationsView(box, nil, time.Time{})
		resp.Email = emailView(pub)
		writeJSON(w, http.StatusOK, resp)
	}
}

func emailDeleteHandler(database *db.DB, box *backup.SecretBox, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := adminCaller(w, r, database, logger)
		if !ok {
			return
		}
		pool := database.Pool()
		pub, err := notify.LoadPublic(r.Context(), pool, box, notify.KindEmail)
		if err != nil {
			logger.Error("reading the e-mail channel failed", "err", err)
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
		if err := notify.DeleteChannel(r.Context(), tx, notify.KindEmail); err != nil {
			logger.Error("deleting the e-mail channel failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if err := auditEventAs(r.Context(), tx, p.ClaimsJSON, "notification_channel", "", "delete", map[string]any{
			"kind": notify.KindEmail, "target": pub.Target,
		}); err != nil {
			logger.Error("auditing the e-mail channel failed", "err", err)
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

// emailTestHandler sends a test message to the stored e-mail channel, switched on or not.
// Like the webhook's, the call succeeds either way (200) and the result says how it went.
func emailTestHandler(database *db.DB, box *backup.SecretBox, engine *notify.Engine, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminCaller(w, r, database, logger); !ok {
			return
		}
		if box == nil {
			writeError(w, http.StatusConflict, errSecretsKeyMissing)
			return
		}
		ch, err := notify.LoadChannel(r.Context(), database.Pool(), box, notify.KindEmail)
		if err != nil {
			logger.Error("reading the stored e-mail channel failed", "err", err)
			writeError(w, http.StatusConflict, errNotifyUnreadable)
			return
		}
		if ch == nil {
			writeError(w, http.StatusConflict, errNotifyNoMail)
			return
		}
		res := engine.SendTest(r.Context(), *ch)
		writeJSON(w, http.StatusOK, notificationTestResult{OK: res.OK(), Status: res.Status, Detail: res.Detail})
	}
}
