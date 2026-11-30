package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Off-site copies. Finished sets are copied to the
// admin's S3 or SFTP target through rclone, encrypted with the admin's
// passphrase before they leave this server (rclone "crypt": contents and file
// names). A set counts as present at the target only once its manifest is
// there — it is uploaded last, like the local rename.
//
// The target is never mirrored to the local directory: a lost or emptied local
// disk must not wipe the only surviving copy. Sets are only added, and old ones
// removed with the same retention the local sets get.

// Rclone runs the rclone program. An interface so tests need no network.
type Rclone interface {
	Run(ctx context.Context, env []string, stdin string, args ...string) (string, error)
}

// OSRclone runs a real rclone binary.
type OSRclone struct{ Bin string }

// Run executes rclone with env added to the process environment. On failure the
// error carries the tail of stderr, which is where rclone says what went wrong.
func (r OSRclone) Run(ctx context.Context, env []string, stdin string, args ...string) (string, error) {
	bin := r.Bin
	if bin == "" {
		bin = "rclone"
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(os.Environ(), env...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		tail := strings.TrimSpace(stderr.String())
		if len(tail) > 1500 {
			tail = "…" + tail[len(tail)-1500:]
		}
		if tail == "" {
			return "", fmt.Errorf("rclone: %w", err)
		}
		return "", fmt.Errorf("rclone: %w: %s", err, tail)
	}
	return stdout.String(), nil
}

// remoteBase is the place at the target that holds the encrypted sets, as
// rclone names it ("TKDEST:bucket/folder" or "TKDEST:folder").
func (t Target) remoteBase() string {
	if t.Kind == KindS3 {
		base := remoteDest + ":" + t.Settings.Bucket
		if t.Settings.Path != "" {
			base += "/" + t.Settings.Path
		}
		return base
	}
	return remoteDest + ":" + t.Settings.Path
}

// The two rclone remotes built from environment variables (no config file with
// secrets on disk): the plain destination and the crypt layer over it.
const (
	remoteDest  = "TKDEST"
	remoteCrypt = "TKCRYPT"
)

// OffsiteResult is what one synchronization did.
type OffsiteResult struct {
	Copied      []string
	Removed     []string
	RemoteSets  int
	RemoteBytes int64
}

// Offsite copies sets to a target.
type Offsite struct {
	R   Rclone
	Cfg Config
}

// remoteEnv turns a target into rclone's environment configuration. The
// returned cleanup removes the temporary known_hosts file (SFTP).
func (o *Offsite) remoteEnv(ctx context.Context, t Target, tmpDir string) (env []string, cleanup func(), err error) {
	cleanup = func() {}
	set := func(name, key, val string) {
		env = append(env, "RCLONE_CONFIG_"+name+"_"+key+"="+val)
	}
	obscure := func(plain string) (string, error) {
		out, err := o.R.Run(ctx, nil, plain, "obscure", "-")
		return strings.TrimSpace(out), err
	}
	var base string
	switch t.Kind {
	case KindS3:
		set(remoteDest, "TYPE", "s3")
		set(remoteDest, "PROVIDER", "Other")
		set(remoteDest, "ENV_AUTH", "false")
		set(remoteDest, "ACCESS_KEY_ID", t.Secrets.AccessKey)
		set(remoteDest, "SECRET_ACCESS_KEY", t.Secrets.SecretKey)
		set(remoteDest, "ENDPOINT", t.Settings.Endpoint)
		set(remoteDest, "REGION", t.Settings.Region)
		set(remoteDest, "FORCE_PATH_STYLE", "true")
		// The bucket is the admin's to create; a key that may only write into
		// it must work.
		set(remoteDest, "NO_CHECK_BUCKET", "true")
		if t.Settings.CACert != "" {
			ca := filepath.Join(tmpDir, "ca.pem")
			if err := os.WriteFile(ca, []byte(t.Settings.CACert+"\n"), 0o600); err != nil {
				return nil, cleanup, err
			}
			env = append(env, "RCLONE_CA_CERT="+ca)
		}
		base = t.remoteBase()
	case KindSFTP:
		f, err := os.CreateTemp(tmpDir, "known_hosts-*")
		if err != nil {
			return nil, cleanup, err
		}
		cleanup = func() { _ = os.Remove(f.Name()) }
		if _, err := f.WriteString(t.Settings.HostKey + "\n"); err != nil {
			f.Close()
			cleanup()
			return nil, func() {}, err
		}
		f.Close()
		set(remoteDest, "TYPE", "sftp")
		set(remoteDest, "HOST", t.Settings.Host)
		set(remoteDest, "PORT", strconv.Itoa(t.Settings.Port))
		set(remoteDest, "USER", t.Settings.User)
		set(remoteDest, "KNOWN_HOSTS_FILE", f.Name())
		set(remoteDest, "KEY_USE_AGENT", "false")
		if t.Secrets.Password != "" {
			pw, err := obscure(t.Secrets.Password)
			if err != nil {
				cleanup()
				return nil, func() {}, err
			}
			set(remoteDest, "PASS", pw)
		}
		if t.Secrets.PrivateKey != "" {
			set(remoteDest, "KEY_PEM", t.Secrets.PrivateKey)
		}
		base = t.remoteBase()
	default:
		return nil, cleanup, fmt.Errorf("unknown target kind %q", t.Kind)
	}
	pass, err := obscure(t.Secrets.CryptPassphrase)
	if err != nil {
		cleanup()
		return nil, func() {}, err
	}
	set(remoteCrypt, "TYPE", "crypt")
	set(remoteCrypt, "REMOTE", base)
	set(remoteCrypt, "PASSWORD", pass)
	set(remoteCrypt, "FILENAME_ENCRYPTION", "standard")
	set(remoteCrypt, "DIRECTORY_NAME_ENCRYPTION", "true")
	return env, cleanup, nil
}

// commonFlags bound how long a dead target can hold the daemon up.
var commonFlags = []string{
	"--config", "/dev/null", "--stats", "0", "--log-level", "ERROR",
	"--contimeout", "30s", "--timeout", "2m", "--retries", "3", "--low-level-retries", "5",
}

func (o *Offsite) rc(ctx context.Context, env []string, sub string, args ...string) (string, error) {
	full := append(append([]string{sub}, commonFlags...), args...)
	return o.R.Run(ctx, env, "", full...)
}

// Sync copies every finished local set that is not complete at the target,
// checks the copy, then thins out the target by the local retention.
func (o *Offsite) Sync(ctx context.Context, t Target, sets []SetSummary) (OffsiteResult, error) {
	var res OffsiteResult
	tmp, err := os.MkdirTemp("", "ks-offsite-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmp)
	env, cleanup, err := o.remoteEnv(ctx, t, tmp)
	if err != nil {
		return res, err
	}
	defer cleanup()
	dest := remoteCrypt + ":"

	// mkdir also proves that the credentials and the passphrase work before any
	// data moves, and creates the folder on a first run.
	if _, err := o.rc(ctx, env, "mkdir", dest); err != nil {
		return res, fmt.Errorf("cannot reach the target: %w", redact(err, t))
	}
	complete, incomplete, err := o.remoteSets(ctx, env)
	if err != nil {
		if strings.Contains(err.Error(), "directory not found") {
			return res, errors.New("the bucket or folder was not found at the target — the bucket has to exist already")
		}
		return res, fmt.Errorf("cannot list the target: %w", redact(err, t))
	}

	for _, s := range sets { // newest first: the freshest set is protected first
		if complete[s.Name] {
			continue
		}
		src := filepath.Join(o.Cfg.Dir, s.Name)
		remote := dest + s.Name
		// Everything but the manifest first, the manifest last: a set is complete
		// at the target only once its manifest is there.
		if _, err := o.rc(ctx, env, "copy", src, remote, "--exclude", ManifestFile, "--transfers", "4"); err != nil {
			return res, fmt.Errorf("copying %s: %w", s.Name, redact(err, t))
		}
		if _, err := o.rc(ctx, env, "copyto", filepath.Join(src, ManifestFile), remote+"/"+ManifestFile); err != nil {
			return res, fmt.Errorf("copying %s: %w", s.Name, redact(err, t))
		}
		if _, err := o.rc(ctx, env, "check", src, remote, "--one-way", "--size-only"); err != nil {
			return res, fmt.Errorf("checking the copy of %s: %w", s.Name, redact(err, t))
		}
		complete[s.Name] = true
		delete(incomplete, s.Name)
		res.Copied = append(res.Copied, s.Name)
	}

	res.Removed, err = o.prune(ctx, env, complete, incomplete)
	if err != nil {
		return res, redact(err, t)
	}
	res.RemoteSets = len(complete)
	out, err := o.rc(ctx, env, "size", dest, "--json")
	if err != nil {
		return res, redact(err, t)
	}
	var size struct{ Bytes int64 }
	if err := json.Unmarshal([]byte(out), &size); err == nil {
		res.RemoteBytes = size.Bytes
	}
	return res, nil
}

// remoteSets lists the sets at the target: complete ones (manifest present) and
// leftovers of an interrupted copy.
func (o *Offsite) remoteSets(ctx context.Context, env []string) (complete, incomplete map[string]bool, err error) {
	dirs, err := o.rc(ctx, env, "lsf", remoteCrypt+":", "--dirs-only")
	if err != nil {
		return nil, nil, err
	}
	files, err := o.rc(ctx, env, "lsf", remoteCrypt+":", "--files-only", "-R", "--include", ManifestFile)
	if err != nil {
		return nil, nil, err
	}
	complete, incomplete = map[string]bool{}, map[string]bool{}
	for _, line := range strings.Split(files, "\n") {
		dir, file := path.Split(strings.TrimSpace(line))
		name := strings.TrimSuffix(dir, "/")
		if file == ManifestFile {
			if _, ok := ParseSetName(name); ok {
				complete[name] = true
			}
		}
	}
	for _, line := range strings.Split(dirs, "\n") {
		name := strings.TrimSuffix(strings.TrimSpace(line), "/")
		if _, ok := ParseSetName(name); ok && !complete[name] {
			incomplete[name] = true
		}
	}
	return complete, incomplete, nil
}

// prune removes what the retention plan does not keep, plus leftovers of
// interrupted copies. Only names that are set names are ever touched.
func (o *Offsite) prune(ctx context.Context, env []string, complete, incomplete map[string]bool) ([]string, error) {
	var times []time.Time
	byTime := map[time.Time]string{}
	for name := range complete {
		t, _ := ParseSetName(name)
		times = append(times, t)
		byTime[t] = name
	}
	var doomed []string
	if len(times) > 0 {
		keep := Plan(times, o.Cfg.KeepDaily, o.Cfg.KeepWeekly, o.Cfg.KeepMonthly)
		for t, name := range byTime {
			if !keep[t] {
				doomed = append(doomed, name)
			}
		}
	}
	for name := range incomplete {
		doomed = append(doomed, name)
	}
	sort.Strings(doomed)
	for _, name := range doomed {
		if _, err := o.rc(ctx, env, "purge", remoteCrypt+":"+name); err != nil {
			return nil, fmt.Errorf("removing old copy %s: %w", name, err)
		}
		delete(complete, name)
	}
	return doomed, nil
}

// redact keeps credentials out of anything that gets logged or shown, in case
// a server echoes them back in an error.
func redact(err error, t Target) error {
	msg := err.Error()
	for _, secret := range []string{t.Secrets.AccessKey, t.Secrets.SecretKey, t.Secrets.Password,
		t.Secrets.PrivateKey, t.Secrets.CryptPassphrase} {
		if len(secret) >= 4 {
			msg = strings.ReplaceAll(msg, secret, "***")
		}
	}
	return errors.New(msg)
}
