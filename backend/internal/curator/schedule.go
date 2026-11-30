package curator

import (
	"context"
	"log/slog"
	"time"
)

// checkEvery is how often the schedule looks whether a run is due. The interval itself is a
// setting in hours (app_settings.curator_interval_hours); a minute is close enough to it.
const checkEvery = time.Minute

// Due reports whether the curator is switched on and its last run, failed or not, started at
// least the configured interval ago (or there was none). A failed run waits for the interval
// too: a failure that repeats would otherwise run, and record a failed run, every minute.
func (s *Service) Due(ctx context.Context) (bool, error) {
	var due bool
	err := s.database.Pool().QueryRow(ctx, `
		select st.curator_enabled
		   and coalesce((select max(r.started_at) from curator.run r)
		                  < now() - make_interval(hours => st.curator_interval_hours), true)
		from public.app_settings st
		where st.id
	`).Scan(&due)
	return due, err
}

// RunScheduled runs the checks whenever they are due, until ctx ends. The settings are read on
// every look, so switching the curator off or changing the interval needs no restart. The last
// run is kept in the database, so a restart does not run it again early.
func (s *Service) RunScheduled(ctx context.Context, logger *slog.Logger) {
	look := func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("curator run panicked", "panic", r)
			}
		}()
		due, err := s.Due(ctx)
		if err != nil {
			logger.Error("curator schedule check failed", "err", err)
			return
		}
		if !due {
			return
		}
		summary, err := s.Run(ctx)
		if err != nil {
			logger.Error("curator run failed", "err", err)
			return
		}
		logger.Info("curator run finished", "open", summary.Open, "new", summary.New,
			"resolved", summary.Resolved, "duration", summary.Duration)
	}
	look()
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			look()
		}
	}
}
