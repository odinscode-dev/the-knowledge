package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pullRclone stands in for rclone with a directory as the *decrypted* view of
// the target. It also plays the raw storage: `lsf` on the plain remote names
// opaque folders whenever something is stored, and with wrongPassphrase the
// decrypted view comes back empty, like real rclone crypt that skips names it
// cannot decrypt.
type pullRclone struct {
	remote          string
	wrongPassphrase bool
	failOn          string
	calls           []string
}

func (p *pullRclone) Run(_ context.Context, _ []string, stdin string, args ...string) (string, error) {
	sub := args[0]
	p.calls = append(p.calls, strings.Join(args, " "))
	if p.failOn == sub {
		return "", errors.New("rclone: boom (secret-key-value)")
	}
	pos := positionals(args)
	switch sub {
	case "obscure":
		return "obscured-" + stdin + "\n", nil
	case "lsf":
		spec := pos[0]
		entries, _ := os.ReadDir(p.remote)
		if strings.HasPrefix(spec, remoteDest+":") { // raw storage
			var out []string
			for range entries {
				out = append(out, "x3f9a0c1d/")
				break
			}
			return strings.Join(out, "\n"), nil
		}
		if p.wrongPassphrase {
			return "", nil
		}
		var out []string
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			if hasFlag(args, "--files-only") {
				if _, err := os.Stat(filepath.Join(p.remote, e.Name(), ManifestFile)); err == nil {
					out = append(out, e.Name()+"/"+ManifestFile)
				}
			} else {
				out = append(out, e.Name()+"/")
			}
		}
		return strings.Join(out, "\n"), nil
	case "cat":
		raw, err := os.ReadFile(filepath.Join(p.remote, strings.TrimPrefix(pos[0], remoteCrypt+":")))
		return string(raw), err
	case "copy":
		src := filepath.Join(p.remote, strings.TrimPrefix(pos[0], remoteCrypt+":"))
		entries, err := os.ReadDir(src)
		if err != nil {
			return "", err
		}
		for _, e := range entries {
			raw, _ := os.ReadFile(filepath.Join(src, e.Name()))
			if err := os.WriteFile(filepath.Join(pos[1], e.Name()), raw, 0o600); err != nil {
				return "", err
			}
		}
		return "", nil
	}
	return "", errors.New("pull fake rclone: unexpected " + sub)
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

var pullDay = time.Date(2026, 9, 27, 3, 0, 0, 0, time.UTC)

func newPullFixture(t *testing.T, sets int) (*Offsite, *pullRclone, string) {
	t.Helper()
	remote, local := t.TempDir(), t.TempDir()
	for i := 0; i < sets; i++ {
		localSet(t, remote, pullDay.Add(time.Duration(i)*24*time.Hour))
	}
	rc := &pullRclone{remote: remote}
	return &Offsite{R: rc, Cfg: Config{Dir: local}}, rc, local
}

func TestTargetFromEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	read := func(name string) ([]byte, error) {
		if name == "/pass" {
			return []byte("a long enough passphrase\n"), nil
		}
		return nil, os.ErrNotExist
	}

	if tg, err := TargetFromEnv(env(nil), read); tg != nil || err != nil {
		t.Fatalf("no KS_PULL_KIND must mean 'use the saved target', got %v, %v", tg, err)
	}

	tg, err := TargetFromEnv(env(map[string]string{
		"KS_PULL_KIND": "S3", "KS_PULL_ENDPOINT": "https://s3.example.com/", "KS_PULL_BUCKET": "tk-backups",
		"KS_PULL_REGION": "garage", "KS_PULL_PATH": "/knowledge/",
		"KS_PULL_ACCESS_KEY": "GKaccess", "KS_PULL_SECRET_KEY": "secret-key-value",
		"KS_PULL_PASSPHRASE_FILE": "/pass",
	}), read)
	if err != nil {
		t.Fatal(err)
	}
	if tg.Kind != KindS3 || tg.Settings.Endpoint != "https://s3.example.com" || tg.Settings.Path != "knowledge" ||
		tg.Secrets.CryptPassphrase != "a long enough passphrase" {
		t.Errorf("target = %+v", tg)
	}

	bad := []map[string]string{
		{"KS_PULL_KIND": "s3", "KS_PULL_ENDPOINT": "https://s3.example.com", "KS_PULL_BUCKET": "tk-backups", "KS_PULL_ACCESS_KEY": "k", "KS_PULL_SECRET_KEY": "s"}, // no passphrase
		{"KS_PULL_KIND": "s3", "KS_PULL_PASSPHRASE": "a long enough passphrase"},                                                                                   // no endpoint
		{"KS_PULL_KIND": "ftp", "KS_PULL_PASSPHRASE": "a long enough passphrase"},                                                                                  // unknown kind
		{"KS_PULL_KIND": "sftp", "KS_PULL_PORT": "twenty", "KS_PULL_PASSPHRASE": "a long enough passphrase"},                                                       // port
		{"KS_PULL_KIND": "s3", "KS_PULL_PASSPHRASE_FILE": "/missing"},                                                                                              // unreadable file
	}
	for i, m := range bad {
		if _, err := TargetFromEnv(env(m), read); err == nil {
			t.Errorf("case %d: expected an error", i)
		}
	}
}

func TestListRemoteNewestFirst(t *testing.T) {
	o, _, _ := newPullFixture(t, 3)
	got, err := o.ListRemote(context.Background(), s3Target())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != SetName(pullDay.Add(48*time.Hour)) || got[2] != SetName(pullDay) {
		t.Errorf("sets = %v", got)
	}
}

func TestCheckTarget(t *testing.T) {
	ctx := context.Background()

	o, _, _ := newPullFixture(t, 0)
	if res, err := o.CheckTarget(ctx, s3Target()); err != nil || !res.Empty {
		t.Errorf("empty target: %+v, %v", res, err)
	}

	o, _, _ = newPullFixture(t, 2)
	res, err := o.CheckTarget(ctx, s3Target())
	if err != nil || res.Empty || len(res.Sets) != 2 || res.Sets[0] != SetName(pullDay.Add(24*time.Hour)) {
		t.Errorf("populated target: %+v, %v", res, err)
	}
	if !res.Newest.HasFile(MainDumpFile) {
		t.Errorf("the newest manifest was not read: %+v", res.Newest)
	}

	o, rc, _ := newPullFixture(t, 2)
	rc.wrongPassphrase = true
	if _, err := o.CheckTarget(ctx, s3Target()); !errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("wrong passphrase: %v, want ErrWrongPassphrase", err)
	}

	o, rc, _ = newPullFixture(t, 1)
	rc.failOn = "lsf"
	_, err = o.CheckTarget(ctx, s3Target())
	if err == nil || strings.Contains(err.Error(), "secret-key-value") {
		t.Errorf("an unreachable target must fail without leaking the key: %v", err)
	}
}

func TestCheckTargetWritesNothing(t *testing.T) {
	o, rc, _ := newPullFixture(t, 1)
	if _, err := o.CheckTarget(context.Background(), s3Target()); err != nil {
		t.Fatal(err)
	}
	for _, c := range rc.calls {
		switch strings.Fields(c)[0] {
		case "mkdir", "copy", "copyto", "purge", "delete", "sync", "move":
			t.Errorf("a check must not write to the target: %s", c)
		}
	}
}

func TestPull_FetchesVerifiesAndOnlyThenNamesTheSet(t *testing.T) {
	o, _, local := newPullFixture(t, 2)
	want := SetName(pullDay.Add(24 * time.Hour))
	var verified string
	verify := func(_ context.Context, dir string) error {
		verified = dir
		if !strings.HasSuffix(dir, want+partialSufix) {
			t.Errorf("verified %s, want the partial download", dir)
		}
		if _, err := os.Stat(filepath.Join(dir, MainDumpFile)); err != nil {
			t.Errorf("the download is incomplete when verified: %v", err)
		}
		return nil
	}
	if err := o.Pull(context.Background(), s3Target(), want, verify); err != nil {
		t.Fatal(err)
	}
	if verified == "" {
		t.Error("the download was not verified")
	}
	if _, err := os.Stat(filepath.Join(local, want, ManifestFile)); err != nil {
		t.Errorf("the set is not in place: %v", err)
	}
	if _, err := os.Stat(filepath.Join(local, want+partialSufix)); !os.IsNotExist(err) {
		t.Errorf("the partial folder is still there")
	}
	sets, _ := ListSets(local)
	if len(sets) != 1 || sets[0].Name != want {
		t.Errorf("local sets = %v", sets)
	}
}

func TestPull_ADamagedDownloadLeavesNothingBehind(t *testing.T) {
	o, _, local := newPullFixture(t, 1)
	name := SetName(pullDay)
	err := o.Pull(context.Background(), s3Target(), name, func(context.Context, string) error {
		return errors.New("main.dump: content differs from the manifest")
	})
	if err == nil || !strings.Contains(err.Error(), "does not verify") {
		t.Fatalf("err = %v", err)
	}
	entries, _ := os.ReadDir(local)
	if len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
}

func TestPull_Refusals(t *testing.T) {
	ctx := context.Background()
	ok := func(context.Context, string) error { return nil }

	o, _, _ := newPullFixture(t, 1)
	name := SetName(pullDay)

	if err := o.Pull(ctx, s3Target(), "not-a-set", ok); err == nil {
		t.Error("a bad name was accepted")
	}
	if err := o.Pull(ctx, s3Target(), SetName(pullDay.Add(72*time.Hour)), ok); err == nil || !strings.Contains(err.Error(), "not a complete set") {
		t.Errorf("a set the target does not have: %v", err)
	}

	// An unfinished copy at the target (no manifest) is not a set.
	remote := o.R.(*pullRclone).remote
	if err := os.Remove(filepath.Join(remote, name, ManifestFile)); err != nil {
		t.Fatal(err)
	}
	if err := o.Pull(ctx, s3Target(), name, ok); err == nil {
		t.Error("an incomplete set was fetched")
	}

	// A local set is never overwritten.
	o, _, local := newPullFixture(t, 1)
	if err := os.MkdirAll(filepath.Join(local, name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, name, "keep"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := o.Pull(ctx, s3Target(), name, ok); err == nil || !strings.Contains(err.Error(), "not overwritten") {
		t.Errorf("an existing set: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(local, name, "keep")); string(raw) != "mine" {
		t.Error("the existing set was touched")
	}
}

func TestPull_DownloadErrorsAreRedactedAndClean(t *testing.T) {
	o, rc, local := newPullFixture(t, 1)
	rc.failOn = "copy"
	err := o.Pull(context.Background(), s3Target(), SetName(pullDay), nil)
	if err == nil || strings.Contains(err.Error(), "secret-key-value") {
		t.Fatalf("err = %v", err)
	}
	if entries, _ := os.ReadDir(local); len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
}
