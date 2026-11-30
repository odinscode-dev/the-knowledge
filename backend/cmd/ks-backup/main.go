// ks-backup is the backup container's program: it makes, checks and lists the
// backup sets described in internal/backup.
//
//	ks-backup daemon              run daily at the time from the dashboard, else KS_BACKUP_AT (default)
//	ks-backup once                make one backup now, then copy it off-site
//	ks-backup offsite             copy the sets to the off-site target now
//	ks-backup verify [SET]        check a set (default: the newest)
//	ks-backup list                list the sets
//	ks-backup restore-files SET DIR [db-config]
//	ks-backup open-config SET            (the sealed .env, to stdout; needs KS_BACKUP_KEY)
//	                              unpack the stored files (or the database
//	                              config volume) of a set into DIR
//	ks-backup check-target        prove, read-only, that the off-site target and
//	                              the passphrase work
//	ks-backup pull --list         list the complete sets at the off-site target
//	ks-backup pull SET|latest     fetch a set from the target into the backup
//	                              directory and verify it
//
// check-target and pull read the target from KS_PULL_* variables (docs/OPERATIONS.md,
// "Off-site copy"), or use the one saved in the dashboard when none is set.
//
// The database dumps are restored with pg_restore; scripts/restore-drill.sh
// shows, and proves, the whole procedure.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
)

// catchUpAfter is how old the last success may be at startup before a backup
// is made right away instead of waiting for the next scheduled time — a server
// that was off overnight should not go another day unprotected.
const catchUpAfter = 26 * time.Hour

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := backup.ConfigFromEnv(os.Getenv)
	if err != nil {
		log.Error("invalid configuration", "err", err)
		os.Exit(2)
	}
	cmd, args := "daemon", os.Args[1:]
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	b := backup.New(cfg, log)
	off, closeOff := offsiteRunner(ctx, b, log)
	defer closeOff()

	switch cmd {
	case "daemon":
		daemon(ctx, b, off, log)
	case "once":
		if _, err := b.Run(ctx); err != nil {
			os.Exit(1)
		}
		os.Exit(syncOffsite(ctx, off, log))
	case "offsite":
		os.Exit(syncOffsite(ctx, off, log))
	case "verify":
		os.Exit(verify(ctx, b, args))
	case "list":
		os.Exit(list(cfg))
	case "restore-files":
		os.Exit(restoreFiles(cfg, args))
	case "open-config":
		os.Exit(openConfig(cfg, args))
	case "check-target":
		os.Exit(checkTarget(ctx, b, off, log))
	case "pull":
		os.Exit(pull(ctx, b, off, args, log))
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (daemon, once, offsite, verify, list, restore-files, open-config, check-target, pull)\n", cmd)
		os.Exit(2)
	}
}

// offsiteRunner connects the copy to the off-site target to the database that
// stores its settings. The pool connects lazily: a database that is down
// must not keep the local backups from being attempted.
func offsiteRunner(ctx context.Context, b *backup.Backup, log *slog.Logger) (*backup.OffsiteRunner, func()) {
	pool, err := pgxpool.New(ctx, b.Cfg.DatabaseURL)
	if err != nil {
		log.Error("cannot prepare the database connection for off-site copies", "err", err)
		return nil, func() {}
	}
	box, err := backup.NewSecretBox(b.Cfg.SecretsKey)
	if err != nil && !errors.Is(err, backup.ErrNoSecretsKey) {
		log.Error("KS_SECRETS_KEY is invalid, off-site copies are disabled", "err", err)
	}
	return &backup.OffsiteRunner{B: b, Q: pool, Box: box, R: backup.OSRclone{Bin: b.Cfg.RcloneBin}}, pool.Close
}

// syncOffsite runs one copy to the target and reports how it went; the exit
// code is non-zero when a configured target did not work.
func syncOffsite(ctx context.Context, off *backup.OffsiteRunner, log *slog.Logger) int {
	if off == nil {
		return 1
	}
	if err := off.SyncNow(ctx); err != nil {
		log.Error("off-site copy could not run", "err", err)
		return 1
	}
	if st, err := backup.ReadStatus(off.B.Cfg.Dir); err == nil && st.Offsite != nil && !st.Offsite.OK {
		return 1
	}
	return 0
}

// currentSchedule is the daily run time: what the dashboard saved, else the .env. A
// database that cannot be read keeps the last schedule known, so a hiccup at the wrong
// moment does not move the backup.
func currentSchedule(ctx context.Context, b *backup.Backup, off *backup.OffsiteRunner, last *backup.Schedule, log *slog.Logger) backup.Schedule {
	if off == nil {
		return backup.EnvSchedule(b.Cfg)
	}
	sched, err := backup.LoadSchedule(ctx, off.Q, b.Cfg)
	if err != nil {
		log.Warn("reading the backup time from the settings failed", "err", err)
		if last != nil {
			return *last
		}
	}
	return sched
}

// afterScheduleChange returns when the next run is due once the schedule changed to
// sched. A catch-up run still pending stays as it is: it exists because the last
// successful backup is too old, and a new daily time does not make that any less
// true (the schedule often changes only because the database became readable after
// the daemon started and the dashboard's time replaced the .env one).
func afterScheduleChange(now time.Time, sched backup.Schedule, next time.Time, catchUp bool) (time.Time, bool) {
	if catchUp {
		return next, true
	}
	return sched.Next(now), false
}

func daemon(ctx context.Context, b *backup.Backup, off *backup.OffsiteRunner, log *slog.Logger) {
	sched := currentSchedule(ctx, b, off, nil, log)
	log.Info("backup daemon started", "at", sched.At(), "zone", sched.Zone, "source", sched.Source,
		"dir", b.Cfg.Dir, "keep_daily", b.Cfg.KeepDaily, "keep_weekly", b.Cfg.KeepWeekly, "keep_monthly", b.Cfg.KeepMonthly)

	next := sched.Next(time.Now())
	catchUp := false
	if st, err := backup.ReadStatus(b.Cfg.Dir); err != nil || st.LastSuccessAt == nil || time.Since(*st.LastSuccessAt) > catchUpAfter {
		next, catchUp = time.Now().Add(30*time.Second), true
		log.Info("no recent successful backup, running one shortly", "at", next.Format(time.RFC3339))
	}
	announce := func() {
		shown := next
		if catchUp {
			shown = sched.Next(time.Now())
		}
		if err := backup.WriteScheduleFile(b.Cfg.Dir, sched, shown); err != nil {
			log.Warn("writing the backup schedule failed", "err", err)
		}
	}
	announce()
	// Between the daily runs the daemon looks every few seconds whether the admin
	// saved a target or asked for a copy in the dashboard, so a wrong key shows
	// up at once and not at 03:00.
	poll := time.NewTicker(offsitePollEvery)
	defer poll.Stop()
	timer := time.NewTimer(time.Until(next))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Info("backup daemon stopping")
			return
		case <-timer.C:
			if _, err := b.Run(ctx); err != nil && errors.Is(err, backup.ErrBusy) {
				log.Warn("skipping this run", "reason", err)
			}
			copyOffsite(ctx, off, log)
			sched = currentSchedule(ctx, b, off, &sched, log)
			next, catchUp = sched.Next(time.Now()), false
			timer.Reset(time.Until(next))
			announce()
		case <-poll.C:
			if now := currentSchedule(ctx, b, off, &sched, log); !now.Same(sched) {
				log.Info("backup time changed", "at", now.At(), "zone", now.Zone, "source", now.Source)
				sched = now
				next, catchUp = afterScheduleChange(time.Now(), sched, next, catchUp)
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(time.Until(next))
				announce()
			}
			if off == nil {
				continue
			}
			want, err := off.Wanted(ctx, time.Now())
			if err != nil {
				log.Warn("checking for an off-site copy request failed", "err", err)
				continue
			}
			if want {
				copyOffsite(ctx, off, log)
			}
		}
	}
}

// offsitePollEvery is how often the daemon checks for a saved target or a
// "copy now" request.
const offsitePollEvery = 15 * time.Second

// copyOffsite runs a copy if an off-site runner exists; failures are recorded
// in the status by the runner, so the caller only needs to keep going.
func copyOffsite(ctx context.Context, off *backup.OffsiteRunner, log *slog.Logger) {
	if off == nil {
		return
	}
	if err := off.SyncNow(ctx); err != nil && !errors.Is(err, backup.ErrBusy) {
		log.Error("off-site copy could not run", "err", err)
	}
}

// resolveSet turns "" or "latest" into the newest set's directory.
func resolveSet(dir, name string) (string, error) {
	if name == "" || name == "latest" {
		sets, err := backup.ListSets(dir)
		if err != nil {
			return "", err
		}
		if len(sets) == 0 {
			return "", errors.New("there is no backup set yet")
		}
		name = sets[0].Name
	}
	return filepath.Join(dir, name), nil
}

func verify(ctx context.Context, b *backup.Backup, args []string) int {
	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	dir, err := resolveSet(b.Cfg.Dir, name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := b.Verify(ctx, dir); err != nil {
		fmt.Fprintf(os.Stderr, "%s: NOT OK: %v\n", filepath.Base(dir), err)
		return 1
	}
	fmt.Printf("%s: ok\n", filepath.Base(dir))
	return 0
}

func list(cfg backup.Config) int {
	sets, err := backup.ListSets(cfg.Dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	for _, s := range sets {
		fmt.Printf("%s  %8.1f MB  files=%v graph=%v\n", s.Name, float64(s.SizeBytes)/1e6, s.HasFiles, s.HasGraph)
	}
	if len(sets) == 0 {
		fmt.Println("no backup sets yet")
	}
	return 0
}

func restoreFiles(cfg backup.Config, args []string) int {
	if len(args) < 2 || len(args) > 3 {
		fmt.Fprintln(os.Stderr, "usage: ks-backup restore-files SET DIR [files|db-config]")
		return 2
	}
	archive := backup.FilesArchive
	if len(args) == 3 {
		switch args[2] {
		case "files":
		case "db-config":
			archive = backup.DBConfigArchive
		default:
			fmt.Fprintf(os.Stderr, "unknown archive %q (files, db-config)\n", args[2])
			return 2
		}
	}
	dir, err := resolveSet(cfg.Dir, args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var n int
	if _, statErr := os.Stat(filepath.Join(dir, backup.DBConfigArchiveSealed)); archive == backup.DBConfigArchive && statErr == nil {
		// The key archive is sealed; KS_BACKUP_KEY opens it.
		box, boxErr := backup.NewSealBox(cfg.SealKey)
		if boxErr != nil {
			fmt.Fprintln(os.Stderr, "the database config is sealed:", boxErr)
			return 1
		}
		n, err = backup.RestoreSealedArchive(filepath.Join(dir, backup.DBConfigArchiveSealed), args[1], box)
	} else {
		n, err = backup.RestoreArchive(filepath.Join(dir, archive), args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("restored %d entries into %s\n", n, args[1])
	return 0
}

// pullTarget finds the target for check-target and pull: KS_PULL_* first (a
// server that lost its disk has no database), else the one saved in the
// dashboard.
func pullTarget(ctx context.Context, off *backup.OffsiteRunner) (*backup.Target, error) {
	t, err := backup.TargetFromEnv(os.Getenv, os.ReadFile)
	if err != nil || t != nil {
		return t, err
	}
	if off == nil || off.Box == nil {
		return nil, backup.ErrNoPullTarget
	}
	stored, err := backup.LoadTarget(ctx, off.Q, off.Box)
	if err != nil {
		return nil, fmt.Errorf("%w (reading the saved target: %v)", backup.ErrNoPullTarget, err)
	}
	if stored == nil {
		return nil, backup.ErrNoPullTarget
	}
	return &stored.Target, nil
}

func checkTarget(ctx context.Context, b *backup.Backup, off *backup.OffsiteRunner, log *slog.Logger) int {
	t, err := pullTarget(ctx, off)
	if err != nil {
		fmt.Fprintln(os.Stderr, "check-target:", err)
		return 2
	}
	o := &backup.Offsite{R: backup.OSRclone{Bin: b.Cfg.RcloneBin}, Cfg: b.Cfg}
	res, err := o.CheckTarget(ctx, *t)
	if err != nil {
		fmt.Fprintf(os.Stderr, "check-target: %s: %v\n", t.Label(), err)
		return 1
	}
	if res.Empty {
		fmt.Printf("%s: reachable, the passphrase is accepted, no copies yet\n", t.Label())
		return 0
	}
	fmt.Printf("%s: ok, %d set(s), newest %s (%d files, %d bytes), its manifest was decrypted\n",
		t.Label(), len(res.Sets), res.Sets[0], len(res.Newest.Files), res.Newest.TotalSize())
	return 0
}

func pull(ctx context.Context, b *backup.Backup, off *backup.OffsiteRunner, args []string, log *slog.Logger) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: ks-backup pull --list | SET | latest")
		return 2
	}
	t, err := pullTarget(ctx, off)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pull:", err)
		return 2
	}
	o := &backup.Offsite{R: backup.OSRclone{Bin: b.Cfg.RcloneBin}, Cfg: b.Cfg}
	sets, err := o.ListRemote(ctx, *t)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pull:", err)
		return 1
	}
	if args[0] == "--list" {
		for _, name := range sets {
			fmt.Println(name)
		}
		return 0
	}
	name := args[0]
	if name == "latest" {
		if len(sets) == 0 {
			fmt.Fprintln(os.Stderr, "pull: the target holds no complete set")
			return 1
		}
		name = sets[0]
	}
	unlock, err := backup.LockDir(b.Cfg.Dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pull:", err)
		return 1
	}
	defer unlock()
	if err := o.Pull(ctx, *t, name, b.Verify); err != nil {
		fmt.Fprintln(os.Stderr, "pull:", err)
		return 1
	}
	fmt.Printf("%s fetched into %s and verified\n", name, filepath.Join(b.Cfg.Dir, name))
	return 0
}

// openConfig prints a set's deployment .env to stdout — the first step of a
// rebuild on a fresh machine. The secrets in a set are sealed with KS_BACKUP_KEY,
// which is kept apart from the sets.
func openConfig(cfg backup.Config, args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: ks-backup open-config SET")
		return 2
	}
	dir, err := resolveSet(cfg.Dir, args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	box, err := backup.NewSealBox(cfg.SealKey)
	if err != nil && !errors.Is(err, backup.ErrNoSealKey) {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	plain, err := backup.OpenConfig(dir, box)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open-config:", err)
		return 1
	}
	if _, err := os.Stdout.Write(plain); err != nil {
		return 1
	}
	return 0
}
