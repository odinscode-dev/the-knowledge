package ingest

import (
	"context"
	"time"
)

// discardBlobs removes objects that were stored for a write that then failed.
// The file goes to storage before the database write (so a row never points at
// nothing), which means every refused write — a group the caller is not in, a
// department that does not exist, a document they may not touch — would leave
// its file behind, up to 100 MiB each; a caller could fill the storage with
// refused requests. Best effort and on its own context: the request's may be
// the very thing that failed.
func (s *Service) discardBlobs(paths ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, p := range paths {
		if p == "" {
			continue
		}
		if err := s.files.Delete(ctx, p); err != nil {
			s.logger.Error("discarding a stored file after a failed write failed", "path", p, "err", err)
		}
	}
}
