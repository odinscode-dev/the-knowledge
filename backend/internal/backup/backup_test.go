package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// fakeExec stands in for pg_dump and pg_restore.
type fakeExec struct {
	calls       []string
	failDump    string // substring of the --dbname value whose dump fails (the database name)
	failRestore bool
}

func (f *fakeExec) Run(_ context.Context, env []string, name string, args ...string) error {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch filepath.Base(name) {
	case "pg_dump":
		var file, db string
		for i, a := range args {
			switch a {
			case "--file":
				file = args[i+1]
			case "--dbname":
				db = args[i+1]
			}
		}
		if f.failDump != "" && strings.Contains(db, f.failDump) {
			return errors.New("pg_dump: connection refused")
		}
		return os.WriteFile(file, []byte("PGDMP fake dump of "+db), 0o600)
	case "pg_dumpall":
		var file string
		for i, a := range args {
			if a == "--file" {
				file = args[i+1]
			}
			// The real pg_dumpall reads --dbname as a connection string and fails on
			// a plain name; the fake must be as strict.
			if a == "--dbname" {
				return errors.New("pg_dumpall: error: missing \"=\" after \"postgres\" in connection info string")
			}
		}
		return os.WriteFile(file, []byte("CREATE ROLE supabase_realtime_admin;\n"), 0o600)
	case "pg_restore":
		if f.failRestore {
			return errors.New("pg_restore: not a valid archive")
		}
		return nil
	}
	return errors.New("unexpected program " + name)
}

func newBackup(t *testing.T, ex *fakeExec, now *time.Time) (*Backup, Config) {
	t.Helper()
	root := t.TempDir()
	storage := filepath.Join(root, "storage")
	if err := os.MkdirAll(filepath.Join(storage, "bucket", "obj"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storage, "bucket", "obj", "v1"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	dbConfig := filepath.Join(root, "db-config")
	if err := os.MkdirAll(dbConfig, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dbConfig, "pgsodium_root.key"), []byte("0123abcd"), 0o600); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(root, ".env")
	if err := os.WriteFile(envFile, []byte("JWT_SECRET=s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Dir:              filepath.Join(root, "backups"),
		DatabaseURL:      "postgres://postgres:pw@db:5432/postgres?sslmode=disable",
		GraphDatabaseURL: "postgres://graph:gpw@graph-db:5432/knowledge_graph",
		StorageDir:       storage,
		DBConfigDir:      dbConfig,
		EnvFile:          envFile,
		SealKey:          testSealKey,
		KeepDaily:        3, KeepWeekly: 0, KeepMonthly: 0,
	}
	return &Backup{Cfg: cfg, Exec: ex, Now: func() time.Time { return *now },
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, cfg
}

func TestRun_PublishesAVerifiedSet(t *testing.T) {
	now := time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC)
	ex := &fakeExec{}
	b, cfg := newBackup(t, ex, &now)

	res, err := b.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	dir := filepath.Join(cfg.Dir, res.Name)
	for _, f := range []string{GlobalsFile, MainDumpFile, GraphDumpFile, FilesArchive, DBConfigArchiveSealed, ConfigFileSealed, ManifestFile} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("set is missing %s: %v", f, err)
		}
	}
	if entries, _ := filepath.Glob(filepath.Join(cfg.Dir, "*"+partialSufix)); len(entries) != 0 {
		t.Errorf("no .partial directory may remain: %v", entries)
	}
	if info, _ := os.Stat(filepath.Join(dir, ConfigFileSealed)); info.Mode().Perm() != 0o600 {
		t.Errorf("the sealed secrets must be 0600, got %v", info.Mode().Perm())
	}
	if err := b.Verify(context.Background(), dir); err != nil {
		t.Errorf("a fresh set must verify: %v", err)
	}
	st, err := ReadStatus(cfg.Dir)
	if err != nil || !st.OK || st.LastSet != res.Name || st.LastSuccessAt == nil {
		t.Errorf("status = %+v, err %v", st, err)
	}
	// Passwords must not appear on any command line.
	for _, c := range ex.calls {
		if strings.Contains(c, "pw") || strings.Contains(c, "gpw") {
			t.Errorf("a password leaked into a command line: %s", c)
		}
	}
}

func TestRun_FailedDumpLeavesNothingAndIsRecorded(t *testing.T) {
	now := time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC)
	ex := &fakeExec{}
	b, cfg := newBackup(t, ex, &now)
	if _, err := b.Run(context.Background()); err != nil { // one good set first
		t.Fatal(err)
	}
	good, _ := ReadStatus(cfg.Dir)

	now = now.Add(24 * time.Hour)
	ex.failDump = "knowledge_graph"
	if _, err := b.Run(context.Background()); err == nil {
		t.Fatal("a failing dump must fail the run")
	}
	sets, _ := ListSets(cfg.Dir)
	if len(sets) != 1 {
		t.Errorf("the failed run must not publish a set, have %d", len(sets))
	}
	if partial, _ := filepath.Glob(filepath.Join(cfg.Dir, "*"+partialSufix)); len(partial) != 0 {
		t.Errorf("partial directory left behind: %v", partial)
	}
	st, _ := ReadStatus(cfg.Dir)
	if st.OK || !strings.Contains(st.Message, "graph database") {
		t.Errorf("status must say what failed: %+v", st)
	}
	if st.LastSuccessAt == nil || !st.LastSuccessAt.Equal(*good.LastSuccessAt) || st.LastSet != good.LastSet {
		t.Errorf("a failure must keep the last success on record: %+v vs %+v", st, good)
	}
}

func TestRun_VerificationFailureIsNotPublished(t *testing.T) {
	now := time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC)
	b, cfg := newBackup(t, &fakeExec{failRestore: true}, &now)
	if _, err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "verification failed") {
		t.Fatalf("want a verification failure, got %v", err)
	}
	if sets, _ := ListSets(cfg.Dir); len(sets) != 0 {
		t.Errorf("an unverified set must not be published: %v", sets)
	}
}

func TestVerify_DetectsCorruption(t *testing.T) {
	now := time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC)
	b, cfg := newBackup(t, &fakeExec{}, &now)
	res, err := b.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cfg.Dir, res.Name)

	f, err := os.OpenFile(filepath.Join(dir, MainDumpFile), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("X"), 3); err != nil { // flip one byte
		t.Fatal(err)
	}
	f.Close()
	if err := b.Verify(context.Background(), dir); err == nil || !strings.Contains(err.Error(), MainDumpFile) {
		t.Errorf("a changed dump must be caught by its checksum, got %v", err)
	}

	if err := os.Remove(filepath.Join(dir, FilesArchive)); err != nil {
		t.Fatal(err)
	}
	if err := b.Verify(context.Background(), dir); err == nil {
		t.Error("a missing file must be caught")
	}
}

func TestRun_ThinsOutOldSetsButNothingElse(t *testing.T) {
	now := time.Date(2026, 9, 20, 3, 0, 0, 0, time.UTC)
	b, cfg := newBackup(t, &fakeExec{}, &now)
	// A foreign file and directory the pruner must never touch.
	if err := os.MkdirAll(filepath.Join(cfg.Dir, "keep-me"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.Dir, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if _, err := b.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		now = now.Add(24 * time.Hour)
	}
	sets, _ := ListSets(cfg.Dir)
	if len(sets) != 3 {
		t.Errorf("keepDaily=3 must leave 3 sets, have %d", len(sets))
	}
	if sets[0].CreatedAt.Day() != 25 {
		t.Errorf("the newest set must survive, newest is %v", sets[0].CreatedAt)
	}
	for _, name := range []string{"keep-me", "notes.txt"} {
		if _, err := os.Stat(filepath.Join(cfg.Dir, name)); err != nil {
			t.Errorf("%s is not a backup set and must not be deleted: %v", name, err)
		}
	}
}

func TestRun_RefusesWhileAnotherBackupRuns(t *testing.T) {
	now := time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC)
	b, cfg := newBackup(t, &fakeExec{}, &now)
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	unlock, err := LockDir(cfg.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := b.Run(context.Background()); !errors.Is(err, ErrBusy) {
		t.Errorf("want ErrBusy, got %v", err)
	}
}

func TestPgConn_KeepsThePasswordOutOfTheArguments(t *testing.T) {
	args, env, err := pgConn("postgres://postgres:p%40ss@db:6543/app?sslmode=require")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "p@ss") || strings.Contains(joined, "p%40ss") {
		t.Errorf("password in arguments: %s", joined)
	}
	if !strings.Contains(joined, "--host db") || !strings.Contains(joined, "--port 6543") || !strings.Contains(joined, "--dbname app") {
		t.Errorf("connection flags wrong: %s", joined)
	}
	if strings.Join(env, ",") != "PGPASSWORD=p@ss,PGSSLMODE=require" {
		t.Errorf("env = %v", env)
	}
	if _, _, err := pgConn("mysql://x"); err == nil {
		t.Error("a non-postgres URL must be rejected")
	}
}

func TestConfigFromEnv(t *testing.T) {
	env := map[string]string{"KS_BACKUP_DIR": "/b", "KS_BACKUP_DATABASE_URL": "postgres://x", "KS_BACKUP_AT": "04:30", "KS_BACKUP_KEEP_DAILY": "10"}
	c, err := ConfigFromEnv(func(k string) string { return env[k] })
	if err != nil || c.Hour != 4 || c.Minute != 30 || c.KeepDaily != 10 || c.KeepWeekly != 4 || c.KeepMonthly != 6 {
		t.Errorf("config = %+v, err %v", c, err)
	}
	for name, bad := range map[string]map[string]string{
		"missing dir":  {"KS_BACKUP_DATABASE_URL": "postgres://x"},
		"missing db":   {"KS_BACKUP_DIR": "/b"},
		"bad clock":    {"KS_BACKUP_DIR": "/b", "KS_BACKUP_DATABASE_URL": "postgres://x", "KS_BACKUP_AT": "25:00"},
		"bad number":   {"KS_BACKUP_DIR": "/b", "KS_BACKUP_DATABASE_URL": "postgres://x", "KS_BACKUP_KEEP_DAILY": "many"},
		"zero daily":   {"KS_BACKUP_DIR": "/b", "KS_BACKUP_DATABASE_URL": "postgres://x", "KS_BACKUP_KEEP_DAILY": "0"},
		"negative one": {"KS_BACKUP_DIR": "/b", "KS_BACKUP_DATABASE_URL": "postgres://x", "KS_BACKUP_KEEP_WEEKLY": "-1"},
	} {
		if _, err := ConfigFromEnv(func(k string) string { return bad[k] }); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func TestBuildOverview_Health(t *testing.T) {
	now := time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)
	ov, _ := BuildOverview("", now, DefaultStaleAfter)
	if ov.Health != HealthNoSetup {
		t.Errorf("no directory configured: %s", ov.Health)
	}
	ov, _ = BuildOverview(filepath.Join(t.TempDir(), "absent"), now, DefaultStaleAfter)
	if ov.Health != HealthNoSetup {
		t.Errorf("directory missing: %s", ov.Health)
	}
	dir := t.TempDir()
	if ov, _ = BuildOverview(dir, now, DefaultStaleAfter); ov.Health != HealthNever {
		t.Errorf("empty directory: %s", ov.Health)
	}
	recent := now.Add(-2 * time.Hour)
	_ = WriteStatus(dir, Status{LastAttemptAt: recent, LastSuccessAt: &recent, OK: true})
	if ov, _ = BuildOverview(dir, now, DefaultStaleAfter); ov.Health != HealthOK {
		t.Errorf("recent success: %s", ov.Health)
	}
	old := now.Add(-40 * time.Hour)
	_ = WriteStatus(dir, Status{LastAttemptAt: old, LastSuccessAt: &old, OK: true})
	if ov, _ = BuildOverview(dir, now, DefaultStaleAfter); ov.Health != HealthStale {
		t.Errorf("old success: %s", ov.Health)
	}
	_ = WriteStatus(dir, Status{LastAttemptAt: recent, LastSuccessAt: &old, OK: false, Message: "boom"})
	if ov, _ = BuildOverview(dir, now, DefaultStaleAfter); ov.Health != HealthFailed {
		t.Errorf("failed attempt: %s", ov.Health)
	}
}

func TestArchive_RoundTripKeepsContentModeAndXattrs(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	obj := filepath.Join(src, "bucket", "obj")
	if err := os.MkdirAll(obj, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(obj, "v1")
	if err := os.WriteFile(file, []byte("pdf bytes"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := unix.Lsetxattr(file, "user.supabase.content-type", []byte("application/pdf"), 0); err != nil {
		t.Skipf("this filesystem does not support user xattrs: %v", err)
	}

	archive := filepath.Join(t.TempDir(), FilesArchive)
	n, err := ArchiveDir(src, archive)
	if err != nil || n != 3 { // bucket/, bucket/obj/, bucket/obj/v1
		t.Fatalf("ArchiveDir = %d, %v", n, err)
	}
	dst := filepath.Join(t.TempDir(), "restored")
	if _, err := RestoreArchive(archive, dst); err != nil {
		t.Fatalf("RestoreArchive: %v", err)
	}
	got := filepath.Join(dst, "bucket", "obj", "v1")
	if b, _ := os.ReadFile(got); string(b) != "pdf bytes" {
		t.Errorf("content = %q", b)
	}
	if info, _ := os.Stat(got); info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v", info.Mode().Perm())
	}
	buf := make([]byte, 64)
	sz, err := unix.Lgetxattr(got, "user.supabase.content-type", buf)
	if err != nil || string(buf[:sz]) != "application/pdf" {
		t.Errorf("the content-type xattr did not survive: %q, %v", buf[:max(sz, 0)], err)
	}
}

func TestRestoreArchive_RefusesPathTraversal(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "evil.tar.gz")
	f, _ := os.Create(archive)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "../escaped.txt", Mode: 0o644, Size: 1, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("x"))
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()

	parent := t.TempDir()
	if _, err := RestoreArchive(archive, filepath.Join(parent, "dst")); err == nil {
		t.Error("an entry escaping the target must be refused")
	}
	if _, err := os.Stat(filepath.Join(parent, "escaped.txt")); err == nil {
		t.Error("the file was written outside the target")
	}
}

func TestVerify_RejectsARolesFileWithoutRoles(t *testing.T) {
	now := time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC)
	b, cfg := newBackup(t, &fakeExec{}, &now)
	res, err := b.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cfg.Dir, res.Name)
	// Replace the roles file with junk and refresh the manifest, so only the
	// content check (not the checksum) can catch it.
	if err := os.WriteFile(filepath.Join(dir, GlobalsFile), []byte("-- nothing here\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _ := ReadManifest(dir)
	if _, err := writeManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	if err := b.Verify(context.Background(), dir); err == nil || !strings.Contains(err.Error(), GlobalsFile) {
		t.Errorf("a roles file without roles must fail verification, got %v", err)
	}
}

func TestRun_DumpsTheGraphWithTheMatchingClient(t *testing.T) {
	now := time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC)
	ex := &fakeExec{}
	b, _ := newBackup(t, ex, &now)
	b.Cfg.GraphDumpBin = "/usr/libexec/postgresql16/pg_dump"
	if _, err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	var mainBin, graphBin string
	for _, c := range ex.calls {
		switch {
		case strings.Contains(c, "--dbname postgres"):
			mainBin = strings.Fields(c)[0]
		case strings.Contains(c, "--dbname knowledge_graph"):
			graphBin = strings.Fields(c)[0]
		}
	}
	if mainBin != "pg_dump" {
		t.Errorf("the main database must be dumped with pg_dump, got %q", mainBin)
	}
	if graphBin != "/usr/libexec/postgresql16/pg_dump" {
		t.Errorf("the graph must be dumped with the configured client, got %q", graphBin)
	}
}

// The set directories are private to the backup container (mode 0700, they hold
// the .env), so the backend must get the list from status.json, and an overview
// without sets must serialize as [] — a null broke the dashboard.
func TestOverview_SetsComeFromStatusIndex(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	recent := now.Add(-time.Hour)
	if err := WriteStatus(dir, Status{LastAttemptAt: recent, LastSuccessAt: &recent, OK: true}); err != nil {
		t.Fatal(err)
	}
	ov, err := BuildOverview(dir, now, DefaultStaleAfter)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ov)
	if !strings.Contains(string(raw), `"sets":[]`) {
		t.Errorf("empty overview must serialize sets as [], got %s", raw)
	}

	set := SetSummary{Name: "ks-20260929T130137Z", CreatedAt: recent, SizeBytes: 42, HasGraph: true}
	if err := WriteStatus(dir, Status{LastAttemptAt: recent, LastSuccessAt: &recent, OK: true, Sets: []SetSummary{set}}); err != nil {
		t.Fatal(err)
	}
	ov, err = BuildOverview(dir, now, DefaultStaleAfter)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Sets) != 1 || ov.Sets[0].Name != set.Name || ov.TotalBytes != 42 {
		t.Errorf("overview = %+v, want the indexed set and its size", ov)
	}
}

// testSealKey is base64 of 32 bytes.
const testSealKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

// the secrets in a set are sealed with a key that is not in the set — the
// set on its own reveals neither the .env nor the database's key archive.
func TestRun_SealsTheSecretsOfTheSet(t *testing.T) {
	now := time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC)
	b, cfg := newBackup(t, &fakeExec{}, &now)
	res, err := b.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	dir := filepath.Join(cfg.Dir, res.Name)

	for _, plain := range []string{ConfigFile, DBConfigArchive} {
		if _, err := os.Stat(filepath.Join(dir, plain)); err == nil {
			t.Errorf("%s must not be in the set unsealed", plain)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		if strings.Contains(string(raw), "s3cret") || strings.Contains(string(raw), "0123abcd") {
			t.Errorf("%s holds a secret in the clear", e.Name())
		}
	}

	box, err := NewSealBox(testSealKey)
	if err != nil {
		t.Fatal(err)
	}
	env, err := OpenConfig(dir, box)
	if err != nil || string(env) != "JWT_SECRET=s3cret\n" {
		t.Errorf("OpenConfig = %q, %v", env, err)
	}
	if _, err := OpenConfig(dir, nil); !errors.Is(err, ErrNoSealKey) {
		t.Errorf("without the key the config must stay closed, got %v", err)
	}
	other, _ := NewSealBox("QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVowMTIzNDU2Nzg=")
	if _, err := OpenConfig(dir, other); err == nil {
		t.Error("a wrong key must not open the config")
	}

	out := t.TempDir()
	if n, err := RestoreSealedArchive(filepath.Join(dir, DBConfigArchiveSealed), out, box); err != nil || n != 1 {
		t.Fatalf("RestoreSealedArchive = %d, %v", n, err)
	}
	if got, _ := os.ReadFile(filepath.Join(out, "pgsodium_root.key")); string(got) != "0123abcd" {
		t.Errorf("restored key = %q", got)
	}
}

func TestRun_RefusesToWriteSecretsWithoutAKey(t *testing.T) {
	now := time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC)
	b, cfg := newBackup(t, &fakeExec{}, &now)
	b.Cfg.SealKey = ""
	if _, err := b.Run(context.Background()); !errors.Is(err, ErrNoSealKey) {
		t.Fatalf("Run without KS_BACKUP_KEY = %v, want ErrNoSealKey", err)
	}
	if sets, _ := ListSets(cfg.Dir); len(sets) != 0 {
		t.Errorf("a refused run must leave no set behind: %v", sets)
	}
	if partials, _ := filepath.Glob(filepath.Join(cfg.Dir, "*"+partialSufix)); len(partials) != 0 {
		t.Errorf("a refused run must leave no partial set behind: %v", partials)
	}
}

// A set from before sealing keeps its plain names and stays readable.
func TestOpenConfig_ReadsALegacyPlainSet(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ConfigFile), []byte("A=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := OpenConfig(dir, nil)
	if err != nil || string(got) != "A=1\n" {
		t.Errorf("OpenConfig(legacy) = %q, %v", got, err)
	}
}
