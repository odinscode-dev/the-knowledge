package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// fakeRclone stands in for rclone with a directory as the remote. It records
// every call (subcommand + arguments, never the environment) and can be told
// to fail a subcommand.
type fakeRclone struct {
	remote string // directory that plays the crypt remote
	calls  []string
	envs   [][]string
	failOn string
	// failWith is the error text of the failing call (default: a generic one
	// that carries a secret, to prove errors are redacted).
	failWith string
}

func (f *fakeRclone) path(spec string) string {
	return filepath.Join(f.remote, strings.TrimPrefix(spec, remoteCrypt+":"))
}

func (f *fakeRclone) Run(_ context.Context, env []string, stdin string, args ...string) (string, error) {
	sub := args[0]
	f.calls = append(f.calls, strings.Join(args, " "))
	f.envs = append(f.envs, env)
	if f.failOn == sub {
		if f.failWith != "" {
			return "", errors.New(f.failWith)
		}
		return "", errors.New("rclone: boom (secret-key-value)")
	}
	switch sub {
	case "obscure":
		return "obscured-" + stdin + "\n", nil
	case "mkdir":
		return "", os.MkdirAll(f.path(positionals(args)[0]), 0o755)
	case "lsf":
		root := f.path(positionals(args)[0])
		recursive := false
		for _, a := range args {
			recursive = recursive || a == "-R"
		}
		var out []string
		entries, _ := os.ReadDir(f.remote)
		for _, e := range entries {
			if !recursive {
				if e.IsDir() {
					out = append(out, e.Name()+"/")
				}
				continue
			}
			if _, err := os.Stat(filepath.Join(root, e.Name(), ManifestFile)); err == nil {
				out = append(out, e.Name()+"/"+ManifestFile)
			}
		}
		return strings.Join(out, "\n"), nil
	case "copy":
		pos := positionals(args)
		src, dst := pos[0], f.path(pos[1])
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return "", err
		}
		entries, _ := os.ReadDir(src)
		for _, e := range entries {
			if e.Name() == ManifestFile {
				continue
			}
			raw, _ := os.ReadFile(filepath.Join(src, e.Name()))
			if err := os.WriteFile(filepath.Join(dst, e.Name()), raw, 0o600); err != nil {
				return "", err
			}
		}
		return "", nil
	case "copyto":
		pos := positionals(args)
		raw, _ := os.ReadFile(pos[0])
		dst := f.path(pos[1])
		return "", os.WriteFile(dst, raw, 0o600)
	case "check":
		return "", nil
	case "purge":
		return "", os.RemoveAll(f.path(positionals(args)[0]))
	case "size":
		return `{"count":1,"bytes":1234}`, nil
	}
	return "", errors.New("fake rclone: unexpected " + sub)
}

func (f *fakeRclone) remoteNames(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(f.remote)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func s3Target() Target {
	return Target{Kind: KindS3, Enabled: true,
		Settings: Settings{Endpoint: "http://garage:3900", Bucket: "tk-backups", Region: "garage", Path: "knowledge"},
		Secrets:  Secrets{AccessKey: "GKaccess", SecretKey: "secret-key-value", CryptPassphrase: "a long enough passphrase"}}
}

func localSet(t *testing.T, dir string, at time.Time) SetSummary {
	t.Helper()
	name := SetName(at)
	d := filepath.Join(dir, name)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, MainDumpFile), []byte("dump "+name), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeManifest(d, Manifest{}); err != nil {
		t.Fatal(err)
	}
	return SetSummary{Name: name, CreatedAt: at}
}

func TestOffsite_CopiesNewSetsAndSkipsThoseAlreadyThere(t *testing.T) {
	dir := t.TempDir()
	day := time.Date(2026, 9, 27, 3, 0, 0, 0, time.UTC)
	older := localSet(t, dir, day)
	newer := localSet(t, dir, day.Add(24*time.Hour))
	fake := &fakeRclone{remote: t.TempDir()}
	o := &Offsite{R: fake, Cfg: Config{Dir: dir, KeepDaily: 7}}

	res, err := o.Sync(context.Background(), s3Target(), []SetSummary{newer, older})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Copied) != 2 || res.RemoteSets != 2 || res.RemoteBytes != 1234 {
		t.Errorf("result = %+v, want both sets copied", res)
	}
	for _, s := range []SetSummary{older, newer} {
		if _, err := os.Stat(filepath.Join(fake.remote, s.Name, ManifestFile)); err != nil {
			t.Errorf("%s has no manifest at the target: %v", s.Name, err)
		}
	}

	fake.calls = nil
	res, err = o.Sync(context.Background(), s3Target(), []SetSummary{newer, older})
	if err != nil || len(res.Copied) != 0 {
		t.Fatalf("second run copied %v (err %v), want nothing", res.Copied, err)
	}
	for _, c := range fake.calls {
		if strings.HasPrefix(c, "copy ") || strings.HasPrefix(c, "copyto ") {
			t.Errorf("a complete set was copied again: %s", c)
		}
	}
}

func TestOffsite_ManifestGoesLastAndIsWhatMakesASetComplete(t *testing.T) {
	dir := t.TempDir()
	set := localSet(t, dir, time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC))
	fake := &fakeRclone{remote: t.TempDir(), failOn: "check"}
	o := &Offsite{R: fake, Cfg: Config{Dir: dir, KeepDaily: 7}}
	if _, err := o.Sync(context.Background(), s3Target(), []SetSummary{set}); err == nil {
		t.Fatal("a failed check must fail the sync")
	}
	copyIdx, manifestIdx := -1, -1
	for i, c := range fake.calls {
		if strings.HasPrefix(c, "copy ") {
			copyIdx = i
			if !strings.Contains(c, "--exclude "+ManifestFile) {
				t.Errorf("the bulk copy must leave the manifest for last: %s", c)
			}
		}
		if strings.HasPrefix(c, "copyto ") && strings.HasSuffix(c, "/"+ManifestFile) {
			manifestIdx = i
		}
	}
	if copyIdx < 0 || manifestIdx < copyIdx {
		t.Errorf("calls = %v, want files first, manifest after", fake.calls)
	}
}

func TestOffsite_RetentionRemovesOldCopiesAndLeftoversNotUnknownFolders(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 9, 20, 3, 0, 0, 0, time.UTC)
	var local []SetSummary
	for i := 0; i < 4; i++ {
		local = append([]SetSummary{localSet(t, dir, base.Add(time.Duration(i)*24*time.Hour))}, local...)
	}
	fake := &fakeRclone{remote: t.TempDir()}
	// A leftover of an interrupted copy and a folder that is not ours.
	leftover := SetName(base.Add(-48 * time.Hour))
	_ = os.MkdirAll(filepath.Join(fake.remote, leftover), 0o755)
	_ = os.WriteFile(filepath.Join(fake.remote, leftover, MainDumpFile), []byte("x"), 0o600)
	_ = os.MkdirAll(filepath.Join(fake.remote, "somebody-elses-data"), 0o755)

	o := &Offsite{R: fake, Cfg: Config{Dir: dir, KeepDaily: 2}}
	res, err := o.Sync(context.Background(), s3Target(), local)
	if err != nil {
		t.Fatal(err)
	}
	got := fake.remoteNames(t)
	want := []string{local[0].Name, local[1].Name, "somebody-elses-data"}
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("at the target: %v, want the two newest sets and the unknown folder untouched (%v); removed %v", got, want, res.Removed)
	}
	if res.RemoteSets != 2 {
		t.Errorf("remote sets = %d, want 2", res.RemoteSets)
	}
}

func TestOffsite_ErrorsNeverCarrySecrets(t *testing.T) {
	dir := t.TempDir()
	set := localSet(t, dir, time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC))
	fake := &fakeRclone{remote: t.TempDir(), failOn: "mkdir"}
	o := &Offsite{R: fake, Cfg: Config{Dir: dir, KeepDaily: 7}}
	_, err := o.Sync(context.Background(), s3Target(), []SetSummary{set})
	if err == nil || strings.Contains(err.Error(), "secret-key-value") {
		t.Fatalf("error = %v, want a failure without the secret in it", err)
	}
}

func TestOffsite_CredentialsTravelInTheEnvironmentNotTheCommandLine(t *testing.T) {
	dir := t.TempDir()
	set := localSet(t, dir, time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC))
	fake := &fakeRclone{remote: t.TempDir()}
	o := &Offsite{R: fake, Cfg: Config{Dir: dir, KeepDaily: 7}}
	if _, err := o.Sync(context.Background(), s3Target(), []SetSummary{set}); err != nil {
		t.Fatal(err)
	}
	for _, c := range fake.calls {
		for _, secret := range []string{"secret-key-value", "GKaccess", "a long enough passphrase"} {
			if strings.Contains(c, secret) {
				t.Errorf("secret on the command line: %s", c)
			}
		}
	}
	var joined string
	for _, e := range fake.envs[len(fake.envs)-1] {
		joined += e + "\n"
	}
	for _, want := range []string{
		"RCLONE_CONFIG_TKDEST_TYPE=s3", "RCLONE_CONFIG_TKDEST_SECRET_ACCESS_KEY=secret-key-value",
		"RCLONE_CONFIG_TKDEST_ENDPOINT=http://garage:3900", "RCLONE_CONFIG_TKCRYPT_REMOTE=TKDEST:tk-backups/knowledge",
		"RCLONE_CONFIG_TKCRYPT_PASSWORD=obscured-a long enough passphrase", "RCLONE_CONFIG_TKCRYPT_FILENAME_ENCRYPTION=standard",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("environment lacks %q:\n%s", want, joined)
		}
	}
}

func TestSFTPEnvironmentPinsTheHostKey(t *testing.T) {
	fake := &fakeRclone{remote: t.TempDir()}
	o := &Offsite{R: fake}
	tgt := Target{Kind: KindSFTP, Enabled: true,
		Settings: Settings{Host: "nas.lan", Port: 22, User: "backup", Path: "tk", HostKey: "nas.lan ssh-ed25519 AAAAC3Nza"},
		Secrets:  Secrets{Password: "pw-of-the-nas", CryptPassphrase: "a long enough passphrase"}}
	tmp := t.TempDir()
	env, cleanup, err := o.remoteEnv(context.Background(), tgt, tmp)
	if err != nil {
		t.Fatal(err)
	}
	var hostsFile string
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "RCLONE_CONFIG_TKDEST_KNOWN_HOSTS_FILE="); ok {
			hostsFile = v
		}
	}
	raw, err := os.ReadFile(hostsFile)
	if err != nil || !strings.Contains(string(raw), "ssh-ed25519 AAAAC3Nza") {
		t.Fatalf("known_hosts file = %q, %v", raw, err)
	}
	cleanup()
	if _, err := os.Stat(hostsFile); !os.IsNotExist(err) {
		t.Errorf("known_hosts file must be removed after the run")
	}
}

func TestTargetNormalize(t *testing.T) {
	good := s3Target()
	if err := good.Normalize(); err != nil {
		t.Fatalf("valid target rejected: %v", err)
	}
	cases := map[string]func(*Target){
		"endpoint without scheme":   func(x *Target) { x.Settings.Endpoint = "garage:3900" },
		"endpoint with credentials": func(x *Target) { x.Settings.Endpoint = "https://a:b@host" },
		"bucket upper case":         func(x *Target) { x.Settings.Bucket = "TK" },
		"path traversal":            func(x *Target) { x.Settings.Path = "../etc" },
		"missing secret key":        func(x *Target) { x.Secrets.SecretKey = "" },
		"short passphrase":          func(x *Target) { x.Secrets.CryptPassphrase = "short" },
		"unknown kind":              func(x *Target) { x.Kind = "gdrive" },
		"garbage CA certificate":    func(x *Target) { x.Settings.CACert = "not a certificate" },
	}
	for name, mutate := range cases {
		x := s3Target()
		mutate(&x)
		if err := x.Normalize(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	sftp := Target{Kind: KindSFTP, Settings: Settings{Host: "nas.lan", User: "u"},
		Secrets: Secrets{Password: "p", CryptPassphrase: "a long enough passphrase"}}
	if err := sftp.Normalize(); err == nil || !strings.Contains(err.Error(), "host key") {
		t.Errorf("sftp without a pinned host key: %v", err)
	}
}

func TestSecretBox(t *testing.T) {
	if _, err := NewSecretBox(""); !errors.Is(err, ErrNoSecretsKey) {
		t.Errorf("empty key: %v", err)
	}
	if _, err := NewSecretBox("c2hvcnQ="); err == nil {
		t.Error("a short key must be rejected")
	}
	key := "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	box, err := NewSecretBox(key)
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := box.Seal([]byte("hello"))
	if strings.Contains(string(sealed), "hello") {
		t.Error("plaintext visible in the sealed value")
	}
	if plain, err := box.Open(sealed); err != nil || string(plain) != "hello" {
		t.Errorf("round trip: %q %v", plain, err)
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := box.Open(sealed); err == nil {
		t.Error("a modified value must not open")
	}
	other, _ := NewSecretBox("QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVphYmNkZWY=")
	fresh, _ := box.Seal([]byte("hello"))
	if _, err := other.Open(fresh); err == nil {
		t.Error("a different key must not open it")
	}
}

func TestOverview_OffsiteStates(t *testing.T) {
	now := time.Now()
	recent := now.Add(-2 * time.Hour)
	saved := now.Add(-10 * time.Hour)
	pub := &PublicTarget{Kind: KindS3, Enabled: true, UpdatedAt: saved,
		Settings: Settings{Endpoint: "http://garage:3900", Bucket: "tk-backups"}}
	view := func(pub *PublicTarget, st *Status) string {
		ov := Overview{Status: st}
		ov.ApplyTarget(pub, now, DefaultStaleAfter)
		return ov.Offsite.State
	}
	if s := view(nil, nil); s != OffsiteNone {
		t.Errorf("no target: %s", s)
	}
	off := *pub
	off.Enabled = false
	if s := view(&off, nil); s != OffsiteDisabled {
		t.Errorf("disabled: %s", s)
	}
	if s := view(pub, &Status{}); s != OffsitePending {
		t.Errorf("never tried: %s", s)
	}
	ok := &Status{Offsite: &OffsiteStatus{TargetUpdatedAt: saved, LastAttemptAt: recent, LastSuccessAt: &recent, OK: true}}
	if s := view(pub, ok); s != OffsiteOK {
		t.Errorf("ok: %s", s)
	}
	newer := *pub
	newer.UpdatedAt = now
	if s := view(&newer, ok); s != OffsitePending {
		t.Errorf("settings changed since the last attempt: %s", s)
	}
	old := now.Add(-40 * time.Hour)
	stale := &Status{Offsite: &OffsiteStatus{TargetUpdatedAt: saved, LastAttemptAt: recent, LastSuccessAt: &old, OK: true}}
	if s := view(pub, stale); s != OffsiteStale {
		t.Errorf("stale: %s", s)
	}
	failed := &Status{Offsite: &OffsiteStatus{TargetUpdatedAt: saved, LastAttemptAt: recent, LastSuccessAt: &old, Message: "boom"}}
	if s := view(pub, failed); s != OffsiteFailed {
		t.Errorf("failed: %s", s)
	}
}

// positionals returns the arguments of a fake rclone call that are neither the
// subcommand nor a flag or a flag's value.
func positionals(args []string) []string {
	withValue := map[string]bool{"--exclude": true, "--include": true, "--transfers": true, "--config": true,
		"--stats": true, "--log-level": true, "--contimeout": true, "--timeout": true,
		"--retries": true, "--low-level-retries": true}
	var pos []string
	for i := 1; i < len(args); i++ {
		switch {
		case withValue[args[i]]:
			i++
		case strings.HasPrefix(args[i], "-"):
		default:
			pos = append(pos, args[i])
		}
	}
	return pos
}

func TestOffsite_MissingBucketGetsAPlainMessage(t *testing.T) {
	dir := t.TempDir()
	set := localSet(t, dir, time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC))
	fake := &fakeRclone{remote: t.TempDir(), failOn: "lsf", failWith: "rclone: ERROR : error listing: directory not found"}
	o := &Offsite{R: fake, Cfg: Config{Dir: dir, KeepDaily: 7}}
	_, err := o.Sync(context.Background(), s3Target(), []SetSummary{set})
	if err == nil || !strings.Contains(err.Error(), "bucket has to exist") {
		t.Errorf("error = %v", err)
	}
}
