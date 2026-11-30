package backup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Backup runs backups with a Config. Now and Exec are injectable for tests.
type Backup struct {
	Cfg  Config
	Exec Exec
	Now  func() time.Time
	Log  *slog.Logger
}

// New returns a Backup using the real clock and real programs.
func New(cfg Config, log *slog.Logger) *Backup {
	return &Backup{Cfg: cfg, Exec: OSExec{}, Now: time.Now, Log: log}
}

// Result describes a finished backup.
type Result struct {
	Name      string
	Duration  time.Duration
	SizeBytes int64
}

// ErrBusy means another backup holds the lock.
var ErrBusy = errors.New("another backup is already running")

// Run makes one backup set: dump, archive, checksum, verify, publish, thin out
// old sets, and record the outcome in status.json (success or failure). A
// failed run leaves no half-written set behind.
func (b *Backup) Run(ctx context.Context) (Result, error) {
	if err := os.MkdirAll(b.Cfg.Dir, 0o700); err != nil {
		return Result{}, err
	}
	unlock, err := LockDir(b.Cfg.Dir)
	if err != nil {
		return Result{}, err
	}
	defer unlock()

	started := b.Now()
	res, err := b.run(ctx, started)
	b.record(started, res, err)
	return res, err
}

func (b *Backup) run(ctx context.Context, started time.Time) (Result, error) {
	name := SetName(started)
	partial := filepath.Join(b.Cfg.Dir, name+partialSufix)
	final := filepath.Join(b.Cfg.Dir, name)
	res := Result{Name: name}

	b.removePartials() // leftovers of a crashed run; we hold the lock
	if err := os.Mkdir(partial, 0o700); err != nil {
		return res, err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(partial)
		}
	}()

	if err := b.dumpGlobals(ctx, b.Cfg.DatabaseURL, filepath.Join(partial, GlobalsFile)); err != nil {
		return res, fmt.Errorf("database roles: %w", err)
	}
	if err := b.dump(ctx, "pg_dump", b.Cfg.DatabaseURL, filepath.Join(partial, MainDumpFile)); err != nil {
		return res, fmt.Errorf("main database: %w", err)
	}
	if b.Cfg.GraphDatabaseURL != "" {
		if err := b.dump(ctx, b.graphDumpBin(), b.Cfg.GraphDatabaseURL, filepath.Join(partial, GraphDumpFile)); err != nil {
			return res, fmt.Errorf("graph database: %w", err)
		}
	}
	entries := 0
	if b.Cfg.StorageDir != "" {
		n, err := ArchiveDir(b.Cfg.StorageDir, filepath.Join(partial, FilesArchive))
		if err != nil {
			return res, fmt.Errorf("stored files: %w", err)
		}
		entries = n
	}
	dbConfigEntries := 0
	if b.Cfg.DBConfigDir != "" || b.Cfg.EnvFile != "" {
		// What is secret goes into the set only sealed with a key that is not in
		// the set: a copy of the set on its own then reveals none of it.
		box, err := NewSealBox(b.Cfg.SealKey)
		if err != nil {
			return res, fmt.Errorf("the secrets of the set cannot be sealed: %w", err)
		}
		if b.Cfg.DBConfigDir != "" {
			n, err := archiveSealed(b.Cfg.DBConfigDir, filepath.Join(partial, DBConfigArchiveSealed), box)
			if err != nil {
				return res, fmt.Errorf("database config: %w", err)
			}
			dbConfigEntries = n
		}
		if b.Cfg.EnvFile != "" {
			if err := sealFile(box, b.Cfg.EnvFile, filepath.Join(partial, ConfigFileSealed)); err != nil {
				return res, fmt.Errorf("deployment config: %w", err)
			}
		}
	}

	m, err := writeManifest(partial, Manifest{Name: name, StartedAt: started.UTC(), FileEntries: entries, DBConfigEntries: dbConfigEntries})
	if err != nil {
		return res, err
	}
	if err := b.Verify(ctx, partial); err != nil {
		return res, fmt.Errorf("verification failed: %w", err)
	}
	m.FinishedAt = b.Now().UTC()
	if err := saveManifest(partial, m); err != nil {
		return res, err
	}
	if err := os.Rename(partial, final); err != nil {
		return res, err
	}
	published = true
	res.SizeBytes = m.TotalSize()
	res.Duration = b.Now().Sub(started)

	if err := b.Prune(); err != nil {
		// The new set is safe; thinning out is retried on the next run.
		b.Log.Error("pruning old backups failed", "err", err)
	}
	return res, nil
}

// dumpGlobals saves the roles of the database server. Roles belong to the whole
// server, not to one database, so a dump of the database alone cannot restore
// them; without them the objects that other roles own (Supabase's realtime,
// auth and storage roles) cannot be restored cleanly. The restore drill found
// this the first time it ran.
func (b *Backup) dumpGlobals(ctx context.Context, dbURL, dst string) error {
	conn, env, err := pgConn(dbURL)
	if err != nil {
		return err
	}
	// pg_dumpall calls the database to connect to --database; its --dbname
	// means a whole connection string.
	for i, a := range conn {
		if a == "--dbname" {
			conn[i] = "--database"
		}
	}
	args := append([]string{"--globals-only", "--no-password", "--file", dst}, conn...)
	return b.Exec.Run(ctx, env, "pg_dumpall", args...)
}

func (b *Backup) graphDumpBin() string {
	if b.Cfg.GraphDumpBin != "" {
		return b.Cfg.GraphDumpBin
	}
	return "pg_dump"
}

func (b *Backup) dump(ctx context.Context, bin, dbURL, dst string) error {
	conn, env, err := pgConn(dbURL)
	if err != nil {
		return err
	}
	args := append([]string{"--format=custom", "--no-password", "--file", dst}, conn...)
	return b.Exec.Run(ctx, env, bin, args...)
}

// Verify checks a set: every file matches the manifest's size and checksum,
// each database dump has a readable table of contents, and the files archive
// reads to the end with the expected number of entries. It does not restore
// anything; the restore drill (scripts/restore-drill.sh) covers that.
func (b *Backup) Verify(ctx context.Context, dir string) error {
	m, err := ReadManifest(dir)
	if err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	if !m.HasFile(MainDumpFile) {
		return fmt.Errorf("the set has no %s", MainDumpFile)
	}
	var problems []string
	for _, f := range m.Files {
		sum, size, err := hashFile(filepath.Join(dir, f.Name))
		switch {
		case err != nil:
			problems = append(problems, fmt.Sprintf("%s: %v", f.Name, err))
		case size != f.Size || sum != f.SHA256:
			problems = append(problems, fmt.Sprintf("%s: content differs from the manifest", f.Name))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	if m.HasFile(GlobalsFile) {
		raw, err := os.ReadFile(filepath.Join(dir, GlobalsFile))
		if err != nil {
			return fmt.Errorf("%s: %w", GlobalsFile, err)
		}
		if !strings.Contains(string(raw), "CREATE ROLE") {
			return fmt.Errorf("%s contains no roles", GlobalsFile)
		}
	}
	for _, dump := range []string{MainDumpFile, GraphDumpFile} {
		if !m.HasFile(dump) {
			continue
		}
		if err := b.Exec.Run(ctx, nil, "pg_restore", "--list", "--file", os.DevNull, filepath.Join(dir, dump)); err != nil {
			return fmt.Errorf("%s: %w", dump, err)
		}
	}
	if m.HasFile(FilesArchive) {
		n, err := ReadArchive(filepath.Join(dir, FilesArchive), nil)
		if err != nil {
			return fmt.Errorf("%s: %w", FilesArchive, err)
		}
		if n != m.FileEntries {
			return fmt.Errorf("%s has %d entries, the manifest says %d", FilesArchive, n, m.FileEntries)
		}
	}
	if m.HasFile(DBConfigArchive) {
		n, err := ReadArchive(filepath.Join(dir, DBConfigArchive), nil)
		if err != nil {
			return fmt.Errorf("%s: %w", DBConfigArchive, err)
		}
		if n != m.DBConfigEntries {
			return fmt.Errorf("%s has %d entries, the manifest says %d", DBConfigArchive, n, m.DBConfigEntries)
		}
	}
	if m.HasFile(DBConfigArchiveSealed) {
		// Sealed: the checksum above proves it is intact; reading inside needs
		// the key, which a machine that only holds copies of sets may not have.
		if box, err := NewSealBox(b.Cfg.SealKey); err == nil {
			n, err := readSealedArchive(filepath.Join(dir, DBConfigArchiveSealed), box, nil)
			if err != nil {
				return fmt.Errorf("%s: %w", DBConfigArchiveSealed, err)
			}
			if n != m.DBConfigEntries {
				return fmt.Errorf("%s has %d entries, the manifest says %d", DBConfigArchiveSealed, n, m.DBConfigEntries)
			}
		}
	}
	return nil
}

// Prune deletes the sets the retention plan does not keep, and only those:
// nothing whose name is not a finished set is ever touched.
func (b *Backup) Prune() error {
	sets, err := ListSets(b.Cfg.Dir)
	if err != nil {
		return err
	}
	var times []time.Time
	byTime := map[time.Time]string{}
	for _, s := range sets {
		times = append(times, s.CreatedAt)
		byTime[s.CreatedAt] = s.Name
	}
	keep := Plan(times, b.Cfg.KeepDaily, b.Cfg.KeepWeekly, b.Cfg.KeepMonthly)
	var doomed []string
	for t, name := range byTime {
		if !keep[t] {
			doomed = append(doomed, name)
		}
	}
	sort.Strings(doomed)
	var errs []error
	for _, name := range doomed {
		b.Log.Info("removing old backup", "set", name)
		if err := os.RemoveAll(filepath.Join(b.Cfg.Dir, name)); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (b *Backup) removePartials() {
	entries, err := os.ReadDir(b.Cfg.Dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), setPrefix) && strings.HasSuffix(e.Name(), partialSufix) {
			_ = os.RemoveAll(filepath.Join(b.Cfg.Dir, e.Name()))
		}
	}
}

// record writes status.json for an attempt and logs it.
func (b *Backup) record(started time.Time, res Result, runErr error) {
	prev, _ := ReadStatus(b.Cfg.Dir)
	st := Status{LastAttemptAt: started.UTC(), LastSuccessAt: prev.LastSuccessAt, LastSet: prev.LastSet,
		SizeBytes: prev.SizeBytes, Offsite: prev.Offsite}
	st.Sets, _ = ListSets(b.Cfg.Dir)
	if st.Sets == nil {
		st.Sets = []SetSummary{}
	}
	if runErr == nil {
		now := b.Now().UTC()
		st.OK, st.LastSuccessAt, st.LastSet = true, &now, res.Name
		st.DurationMS, st.SizeBytes = res.Duration.Milliseconds(), res.SizeBytes
		b.Log.Info("backup finished", "set", res.Name, "bytes", res.SizeBytes, "took", res.Duration.Round(time.Millisecond).String())
	} else {
		st.OK, st.Message = false, runErr.Error()
		b.Log.Error("backup failed", "err", runErr)
	}
	if err := WriteStatus(b.Cfg.Dir, st); err != nil {
		b.Log.Error("writing backup status failed", "err", err)
	}
}

// LockDir takes an exclusive, non-blocking lock on the backup directory (the
// daemon, `once`, off-site copies and `pull` all use it). The kernel drops it
// when the process dies, so a crash cannot leave it stuck.
func LockDir(dir string) (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN); f.Close() }, nil
}
