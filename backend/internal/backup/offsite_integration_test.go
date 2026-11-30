package backup

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestOffsite_RealRclone runs the copy against a real S3 endpoint with the real
// rclone binary. Opt-in (needs a bucket and credentials):
//
//	KS_TEST_S3_ENDPOINT, KS_TEST_S3_BUCKET, KS_TEST_S3_REGION,
//	KS_TEST_S3_ACCESS_KEY, KS_TEST_S3_SECRET_KEY, KS_TEST_S3_CA_CERT (optional PEM)
//
// It works in a folder of its own inside the bucket and removes it afterwards.
func TestOffsite_RealRclone(t *testing.T) {
	endpoint := os.Getenv("KS_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("KS_TEST_S3_ENDPOINT not set")
	}
	ctx := context.Background()
	folder := "itest-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	target := Target{Kind: KindS3, Enabled: true,
		Settings: Settings{Endpoint: endpoint, Bucket: os.Getenv("KS_TEST_S3_BUCKET"),
			Region: os.Getenv("KS_TEST_S3_REGION"), Path: folder, CACert: os.Getenv("KS_TEST_S3_CA_CERT")},
		Secrets: Secrets{AccessKey: os.Getenv("KS_TEST_S3_ACCESS_KEY"), SecretKey: os.Getenv("KS_TEST_S3_SECRET_KEY"),
			CryptPassphrase: "integration test passphrase"}}
	if err := target.Normalize(); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	day := time.Date(2026, 9, 27, 3, 0, 0, 0, time.UTC)
	older := localSet(t, dir, day)
	newer := localSet(t, dir, day.Add(24*time.Hour))
	if err := os.WriteFile(dir+"/"+newer.Name+"/big.bin", []byte(strings.Repeat("x", 3<<20)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeManifest(dir+"/"+newer.Name, Manifest{}); err != nil {
		t.Fatal(err)
	}

	rc := OSRclone{Bin: os.Getenv("KS_TEST_RCLONE")}
	o := &Offsite{R: rc, Cfg: Config{Dir: dir, KeepDaily: 2}}
	t.Cleanup(func() {
		if os.Getenv("KS_TEST_S3_KEEP") != "" {
			t.Logf("kept: folder %q with passphrase %q", folder, target.Secrets.CryptPassphrase)
			return
		}
		tmp := t.TempDir()
		env, cleanup, err := o.remoteEnv(ctx, target, tmp)
		if err == nil {
			defer cleanup()
			_, _ = rc.Run(ctx, env, "", "purge", "--config", "/dev/null", remoteDest+":"+target.Settings.Bucket+"/"+folder)
		}
	})

	res, err := o.Sync(ctx, target, []SetSummary{newer, older})
	if err != nil {
		t.Fatalf("first sync: %v", err)
	}
	if len(res.Copied) != 2 || res.RemoteSets != 2 {
		t.Fatalf("first sync = %+v", res)
	}
	res, err = o.Sync(ctx, target, []SetSummary{newer, older})
	if err != nil || len(res.Copied) != 0 || res.RemoteSets != 2 {
		t.Fatalf("second sync = %+v, %v; want nothing new", res, err)
	}

	// What the storage itself sees: no readable names, no readable content.
	tmp := t.TempDir()
	env, cleanup, err := o.remoteEnv(ctx, target, tmp)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	raw, err := rc.Run(ctx, env, "", "lsf", "--config", "/dev/null", "-R", remoteDest+":"+target.Settings.Bucket+"/"+folder)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(raw) == "" || strings.Contains(raw, "ks-") || strings.Contains(raw, "manifest") || strings.Contains(raw, "main.dump") {
		t.Errorf("the storage sees readable names:\n%s", raw)
	}

	// The way back (docs/OPERATIONS.md "Off-site copy"): a set fetched with rclone alone
	// is byte-identical to the local one.
	back := t.TempDir()
	if _, err := rc.Run(ctx, env, "", "copy", "--config", "/dev/null", remoteCrypt+":"+newer.Name, back); err != nil {
		t.Fatalf("fetching a set back: %v", err)
	}
	for _, f := range []string{"big.bin", MainDumpFile, ManifestFile} {
		want, _ := os.ReadFile(dir + "/" + newer.Name + "/" + f)
		got, err := os.ReadFile(back + "/" + f)
		if err != nil || string(got) != string(want) {
			t.Errorf("%s differs after the round trip (%v)", f, err)
		}
	}

	// The way back with ks-backup: check, list, pull, verified byte for
	// byte; and what real rclone crypt does with a wrong passphrase.
	chk, err := o.CheckTarget(ctx, target)
	if err != nil || chk.Empty || len(chk.Sets) != 2 || chk.Sets[0] != newer.Name {
		t.Fatalf("CheckTarget = %+v, %v", chk, err)
	}
	if listed, err := o.ListRemote(ctx, target); err != nil || len(listed) != 2 || listed[0] != newer.Name {
		t.Fatalf("ListRemote = %v, %v", listed, err)
	}
	pullDir := t.TempDir()
	po := &Offsite{R: rc, Cfg: Config{Dir: pullDir}}
	if err := po.Pull(ctx, target, newer.Name, func(_ context.Context, dir string) error {
		_, err := ReadManifest(dir)
		return err
	}); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	for _, f := range []string{"big.bin", MainDumpFile, ManifestFile} {
		want, _ := os.ReadFile(dir + "/" + newer.Name + "/" + f)
		got, err := os.ReadFile(pullDir + "/" + newer.Name + "/" + f)
		if err != nil || string(got) != string(want) {
			t.Errorf("%s differs after Pull (%v)", f, err)
		}
	}
	wrong := target
	wrong.Secrets.CryptPassphrase = "a completely different passphrase"
	if _, err := o.CheckTarget(ctx, wrong); !errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("a wrong passphrase gave %v, want ErrWrongPassphrase", err)
	}

	// Retention at the target: with one day kept, the older set goes.
	o.Cfg.KeepDaily = 1
	res, err = o.Sync(ctx, target, []SetSummary{newer})
	if err != nil || res.RemoteSets != 1 || len(res.Removed) != 1 || res.Removed[0] != older.Name {
		t.Fatalf("retention sync = %+v, %v", res, err)
	}
}
