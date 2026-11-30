package backup

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Target kinds the admin can choose. Google Drive and other OAuth services are
// deliberately not among them: a deployment that wants one reaches it through
// an S3 or SFTP endpoint that forwards there.
const (
	KindS3   = "s3"
	KindSFTP = "sftp"
)

// Settings are the non-secret connection details of a target. Only the fields
// of the chosen kind are used.
type Settings struct {
	// S3-compatible storage (Garage, MinIO, Backblaze B2, Hetzner, AWS, ...).
	Endpoint string `json:"endpoint,omitempty"`
	Region   string `json:"region,omitempty"`
	Bucket   string `json:"bucket,omitempty"`
	// CACert is an optional PEM certificate to trust for an https endpoint, for
	// storage behind a private certificate authority. Public information.
	CACert string `json:"ca_cert,omitempty"`
	// SFTP. HostKey is one known_hosts line (`ssh-keyscan host`); it is
	// required, so the login cannot be handed to an impostor.
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	User    string `json:"user,omitempty"`
	HostKey string `json:"host_key,omitempty"`
	// Path is the folder inside the bucket or on the SFTP host.
	Path string `json:"path,omitempty"`
}

// Secrets are everything that must not leak. They are stored sealed
// (SecretBox) and never returned by the API.
type Secrets struct {
	AccessKey  string `json:"access_key,omitempty"`
	SecretKey  string `json:"secret_key,omitempty"`
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	// CryptPassphrase encrypts every copied file and file name before it
	// leaves this server. Without it the copies cannot be read — it must also
	// be kept somewhere that survives losing this server.
	CryptPassphrase string `json:"crypt_passphrase"`
}

// Target is a complete off-site destination.
type Target struct {
	Kind     string
	Settings Settings
	Secrets  Secrets
	Enabled  bool
}

var (
	bucketRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	pathRe   = regexp.MustCompile(`^[A-Za-z0-9._ /-]*$`)
	hostRe   = regexp.MustCompile(`^[A-Za-z0-9.-]+$|^\[[0-9A-Fa-f:.]+\]$`)
	userRe   = regexp.MustCompile(`^[A-Za-z0-9._@-]+$`)
)

// MinPassphrase is the shortest accepted encryption passphrase.
const MinPassphrase = 16

// Normalize trims and defaults the settings in place and reports the first
// problem in words an admin can act on.
func (t *Target) Normalize() error {
	s := &t.Settings
	s.Path = strings.Trim(strings.TrimSpace(s.Path), "/")
	if !pathRe.MatchString(s.Path) || strings.Contains(s.Path, "..") || strings.Contains(s.Path, "//") {
		return invalid("target_folder_invalid", nil)
	}
	switch t.Kind {
	case KindS3:
		s.Endpoint = strings.TrimRight(strings.TrimSpace(s.Endpoint), "/")
		u, err := url.Parse(s.Endpoint)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Path != "" {
			return invalid("target_endpoint_invalid", nil)
		}
		s.Bucket = strings.TrimSpace(s.Bucket)
		if !bucketRe.MatchString(s.Bucket) {
			return invalid("target_bucket_invalid", nil)
		}
		if s.CACert = strings.TrimSpace(s.CACert); s.CACert != "" {
			block, _ := pem.Decode([]byte(s.CACert))
			if block == nil || block.Type != "CERTIFICATE" {
				return invalid("target_ca_cert_invalid", nil)
			}
			if _, err := x509.ParseCertificate(block.Bytes); err != nil {
				return invalid("target_ca_cert_unreadable", map[string]any{"detail": err.Error()})
			}
		}
		if s.Region = strings.TrimSpace(s.Region); s.Region == "" {
			s.Region = "us-east-1"
		}
		if strings.ContainsAny(s.Region, " /") {
			return invalid("target_region_invalid", nil)
		}
		if t.Secrets.AccessKey == "" || t.Secrets.SecretKey == "" {
			return invalid("target_s3_keys_required", nil)
		}
	case KindSFTP:
		s.Host = strings.TrimSpace(s.Host)
		if !hostRe.MatchString(s.Host) {
			return invalid("target_host_invalid", nil)
		}
		if s.Port == 0 {
			s.Port = 22
		}
		if s.Port < 1 || s.Port > 65535 {
			return invalid("target_port_invalid", nil)
		}
		s.User = strings.TrimSpace(s.User)
		if !userRe.MatchString(s.User) {
			return invalid("target_user_required", nil)
		}
		s.HostKey = strings.TrimSpace(s.HostKey)
		if s.HostKey == "" || strings.Contains(s.HostKey, "\n") || len(strings.Fields(s.HostKey)) < 3 {
			return invalid("target_host_key_required", nil)
		}
		if t.Secrets.Password == "" && t.Secrets.PrivateKey == "" {
			return invalid("target_sftp_secret_required", nil)
		}
	default:
		return invalid("target_kind_unknown", map[string]any{"kind": t.Kind})
	}
	if len([]rune(t.Secrets.CryptPassphrase)) < MinPassphrase {
		return invalid("target_passphrase_too_short", map[string]any{"min": MinPassphrase})
	}
	return nil
}

// Label is a short, secret-free description ("s3 backups @ https://host").
func (t Target) Label() string {
	switch t.Kind {
	case KindS3:
		return t.Settings.Bucket + " @ " + t.Settings.Endpoint
	case KindSFTP:
		return t.Settings.User + "@" + t.Settings.Host
	}
	return t.Kind
}

// Stored is a Target as it sits in the database.
type Stored struct {
	Target
	SyncRequested bool
	UpdatedAt     time.Time
}

// Querier is what pgxpool.Pool and pgx.Tx have in common.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// SaveTarget replaces the stored target. Setting sync_requested makes the
// backup container copy right away, so a wrong key shows up at once instead of
// at 03:00.
func SaveTarget(ctx context.Context, q Querier, box *SecretBox, t Target) error {
	if err := t.Normalize(); err != nil {
		return err
	}
	settings, err := json.Marshal(t.Settings)
	if err != nil {
		return err
	}
	plain, err := json.Marshal(t.Secrets)
	if err != nil {
		return err
	}
	sealed, err := box.Seal(plain)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		insert into auth_admin.backup_target (id, kind, settings, secrets, enabled, sync_requested, updated_at)
		values (true, $1, $2, $3, $4, $4, now())
		on conflict (id) do update set kind = excluded.kind, settings = excluded.settings,
			secrets = excluded.secrets, enabled = excluded.enabled,
			sync_requested = excluded.enabled, updated_at = now()`,
		t.Kind, settings, sealed, t.Enabled)
	return err
}

// PublicTarget is the secret-free view the dashboard shows and edits.
type PublicTarget struct {
	Kind      string
	Settings  Settings
	Enabled   bool
	UpdatedAt time.Time
}

// LoadPublic reads the target without opening the secrets (no key needed);
// nil means none is configured.
func LoadPublic(ctx context.Context, q Querier) (*PublicTarget, error) {
	var p PublicTarget
	var raw []byte
	err := q.QueryRow(ctx, `select kind, settings, enabled, updated_at from auth_admin.backup_target`).
		Scan(&p.Kind, &raw, &p.Enabled, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, json.Unmarshal(raw, &p.Settings)
}

// LoadTarget reads and opens the target; nil means none is configured.
func LoadTarget(ctx context.Context, q Querier, box *SecretBox) (*Stored, error) {
	var s Stored
	var raw, sealed []byte
	err := q.QueryRow(ctx, `
		select kind, settings, secrets, enabled, sync_requested, updated_at
		from auth_admin.backup_target`).
		Scan(&s.Kind, &raw, &sealed, &s.Enabled, &s.SyncRequested, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.Settings); err != nil {
		return nil, err
	}
	plain, err := box.Open(sealed)
	if err != nil {
		return nil, err
	}
	return &s, json.Unmarshal(plain, &s.Secrets)
}

// DeleteTarget forgets the target. Copies already made stay where they are.
func DeleteTarget(ctx context.Context, q Querier) error {
	_, err := q.Exec(ctx, `delete from auth_admin.backup_target`)
	return err
}

// ClearSyncRequest resets the "copy now" flag.
func ClearSyncRequest(ctx context.Context, q Querier) error {
	_, err := q.Exec(ctx, `update auth_admin.backup_target set sync_requested = false`)
	return err
}

// RequestSync asks the backup container to copy now; false when no target is
// configured or it is switched off.
func RequestSync(ctx context.Context, q Querier) (bool, error) {
	tag, err := q.Exec(ctx, `update auth_admin.backup_target set sync_requested = true where enabled`)
	return tag.RowsAffected() > 0, err
}
