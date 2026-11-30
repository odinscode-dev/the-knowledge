package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The way back from the off-site target. A server
// that lost its disk has neither the local sets nor, possibly, the database
// that stores the target settings; what the admin still has is the target's
// address and keys and the passphrase from the password manager. So the target
// can be given through KS_PULL_* variables and the program needs nothing else.
//
// Nothing here writes to the target and nothing mirrors it: sets are only read.

// ErrWrongPassphrase reports that the target holds data the given passphrase
// cannot read.
var ErrWrongPassphrase = errors.New("the target holds copies, but this passphrase does not decrypt them")

// ErrNoPullTarget reports that neither KS_PULL_* nor a saved target is there.
var ErrNoPullTarget = errors.New("no target: set KS_PULL_KIND and the other KS_PULL_* variables, or save a target in the dashboard")

// TargetFromEnv reads a target from KS_PULL_* variables. It returns nil, nil
// when KS_PULL_KIND is not set, meaning "use the saved target".
//
//	KS_PULL_KIND           s3 or sftp
//	KS_PULL_PASSPHRASE     the encryption passphrase; or KS_PULL_PASSPHRASE_FILE
//	                       (e.g. /dev/stdin, so it never sits in the environment)
//	s3:   KS_PULL_ENDPOINT, KS_PULL_REGION, KS_PULL_BUCKET, KS_PULL_PATH,
//	      KS_PULL_ACCESS_KEY, KS_PULL_SECRET_KEY, KS_PULL_CA_CERT_FILE (PEM)
//	sftp: KS_PULL_HOST, KS_PULL_PORT, KS_PULL_USER, KS_PULL_HOST_KEY (one
//	      known_hosts line), KS_PULL_PATH, KS_PULL_PASSWORD or
//	      KS_PULL_PRIVATE_KEY_FILE
//
// Keys and the passphrase also have a *_FILE form; a file wins over the plain
// variable. Nothing is taken from the command line, where it would show up in
// the process list and the shell history.
func TargetFromEnv(getenv func(string) string, readFile func(string) ([]byte, error)) (*Target, error) {
	kind := strings.ToLower(strings.TrimSpace(getenv("KS_PULL_KIND")))
	if kind == "" {
		return nil, nil
	}
	value := func(name string) (string, error) {
		if file := getenv(name + "_FILE"); file != "" {
			raw, err := readFile(file)
			if err != nil {
				return "", fmt.Errorf("%s_FILE: %w", name, err)
			}
			return strings.TrimRight(string(raw), "\r\n"), nil
		}
		return getenv(name), nil
	}
	var err error
	t := &Target{Kind: kind, Enabled: true}
	t.Settings.Endpoint, t.Settings.Region = getenv("KS_PULL_ENDPOINT"), getenv("KS_PULL_REGION")
	t.Settings.Bucket, t.Settings.Path = getenv("KS_PULL_BUCKET"), getenv("KS_PULL_PATH")
	t.Settings.Host, t.Settings.User, t.Settings.HostKey = getenv("KS_PULL_HOST"), getenv("KS_PULL_USER"), getenv("KS_PULL_HOST_KEY")
	if port := getenv("KS_PULL_PORT"); port != "" {
		if t.Settings.Port, err = strconv.Atoi(port); err != nil {
			return nil, fmt.Errorf("KS_PULL_PORT is not a number: %q", port)
		}
	}
	if t.Settings.CACert, err = value("KS_PULL_CA_CERT"); err != nil {
		return nil, err
	}
	if t.Secrets.AccessKey, err = value("KS_PULL_ACCESS_KEY"); err != nil {
		return nil, err
	}
	if t.Secrets.SecretKey, err = value("KS_PULL_SECRET_KEY"); err != nil {
		return nil, err
	}
	if t.Secrets.Password, err = value("KS_PULL_PASSWORD"); err != nil {
		return nil, err
	}
	if t.Secrets.PrivateKey, err = value("KS_PULL_PRIVATE_KEY"); err != nil {
		return nil, err
	}
	if t.Secrets.CryptPassphrase, err = value("KS_PULL_PASSPHRASE"); err != nil {
		return nil, err
	}
	if err := t.Normalize(); err != nil {
		return nil, fmt.Errorf("KS_PULL_*: %w", err)
	}
	return t, nil
}

// session is a target with its rclone environment ready.
type session struct {
	o       *Offsite
	t       Target
	env     []string
	cleanup func()
}

func (o *Offsite) open(ctx context.Context, t Target) (*session, error) {
	tmp, err := os.MkdirTemp("", "ks-pull-")
	if err != nil {
		return nil, err
	}
	env, cleanup, err := o.remoteEnv(ctx, t, tmp)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return nil, err
	}
	return &session{o: o, t: t, env: env, cleanup: func() { cleanup(); _ = os.RemoveAll(tmp) }}, nil
}

// ListRemote returns the complete sets at the target, newest first. A set is
// complete once its manifest is there.
func (o *Offsite) ListRemote(ctx context.Context, t Target) ([]string, error) {
	s, err := o.open(ctx, t)
	if err != nil {
		return nil, redact(err, t)
	}
	defer s.cleanup()
	complete, _, err := o.remoteSets(ctx, s.env)
	if err != nil {
		return nil, fmt.Errorf("cannot list the target: %w", redact(err, t))
	}
	names := make([]string, 0, len(complete))
	for name := range complete {
		names = append(names, name)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names))) // the names sort by time
	return names, nil
}

// CheckResult is what a check found at the target.
type CheckResult struct {
	// Empty means the target holds no copies at all yet.
	Empty bool
	Sets  []string // complete sets, newest first
	// Newest is the manifest of the newest set, read and decrypted.
	Newest Manifest
}

// CheckTarget proves, without writing anything, that the address, the keys and
// the passphrase work: it lists the target, tells "empty" from "cannot decrypt"
// and reads the newest set's manifest through the decryption.
func (o *Offsite) CheckTarget(ctx context.Context, t Target) (CheckResult, error) {
	var res CheckResult
	s, err := o.open(ctx, t)
	if err != nil {
		return res, redact(err, t)
	}
	defer s.cleanup()

	// What the storage itself holds, without decryption.
	raw, err := o.rc(ctx, s.env, "lsf", t.remoteBase(), "--dirs-only")
	if err != nil {
		if strings.Contains(err.Error(), "directory not found") {
			return res, errors.New("the bucket or folder was not found at the target")
		}
		return res, fmt.Errorf("cannot reach the target: %w", redact(err, t))
	}
	complete, _, err := o.remoteSets(ctx, s.env)
	if err != nil {
		return res, fmt.Errorf("cannot list the target: %w", redact(err, t))
	}
	if len(complete) == 0 {
		if strings.TrimSpace(raw) != "" {
			// Folders are there, but none has a name we can read: either the
			// passphrase is wrong, or every copy is still unfinished.
			return res, ErrWrongPassphrase
		}
		res.Empty = true
		return res, nil
	}
	for name := range complete {
		res.Sets = append(res.Sets, name)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(res.Sets)))
	out, err := o.rc(ctx, s.env, "cat", remoteCrypt+":"+res.Sets[0]+"/"+ManifestFile)
	if err != nil {
		return res, fmt.Errorf("cannot read the manifest of %s: %w", res.Sets[0], redact(err, t))
	}
	if err := json.Unmarshal([]byte(out), &res.Newest); err != nil {
		return res, ErrWrongPassphrase
	}
	if !res.Newest.HasFile(MainDumpFile) {
		return res, fmt.Errorf("the manifest of %s lists no %s", res.Sets[0], MainDumpFile)
	}
	return res, nil
}

// Pull fetches one set into the local backup directory. The set is downloaded
// under a partial name, checked with `verify` and only then given its real
// name, so an interrupted or damaged download never looks like a set. An
// existing local set of that name is never overwritten.
func (o *Offsite) Pull(ctx context.Context, t Target, set string, verify func(ctx context.Context, dir string) error) error {
	if _, ok := ParseSetName(set); !ok {
		return fmt.Errorf("%q is not a set name (ks-YYYYMMDDTHHMMSSZ)", set)
	}
	final := filepath.Join(o.Cfg.Dir, set)
	if _, err := os.Stat(final); err == nil {
		return fmt.Errorf("%s exists locally already; it is not overwritten", final)
	}
	s, err := o.open(ctx, t)
	if err != nil {
		return redact(err, t)
	}
	defer s.cleanup()
	complete, _, err := o.remoteSets(ctx, s.env)
	if err != nil {
		return fmt.Errorf("cannot list the target: %w", redact(err, t))
	}
	if !complete[set] {
		return fmt.Errorf("%s is not a complete set at the target", set)
	}

	staging := final + partialSufix
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return err
	}
	fail := func(err error) error {
		_ = os.RemoveAll(staging)
		return err
	}
	if _, err := o.rc(ctx, s.env, "copy", remoteCrypt+":"+set, staging, "--transfers", "4"); err != nil {
		return fail(fmt.Errorf("downloading %s: %w", set, redact(err, t)))
	}
	if verify != nil {
		if err := verify(ctx, staging); err != nil {
			return fail(fmt.Errorf("the downloaded %s does not verify: %w", set, err))
		}
	}
	if err := os.Rename(staging, final); err != nil {
		return fail(err)
	}
	return nil
}
