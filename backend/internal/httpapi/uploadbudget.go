package httpapi

import (
	"context"
	"net/http"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
)

// An upload lives in the backend's memory several times over: the body read in full, what is
// extracted from it, the copy handed to the file store. Four 100 MiB uploads at once would push
// the container (BACKEND_MEM_LIMIT, 1 GiB by default) into the OOM killer, and with it every
// other request. uploadBudget holds a bounded share of memory; an upload waits for its share
// and is told to come back later if none frees up.
//
// Three rules keep one client from holding the budget against everyone else:
//   - the body length must be declared (411 otherwise): the share is claimed from it, and a
//     streamed body without one would have to claim the largest possible share;
//   - the body must arrive within uploadReadTime, so a client that sends a byte a minute does not
//     hold its share for good;
//   - one person has at most uploadsPerUser uploads running at once.
const (
	// uploadMemoryBudget is the memory all running uploads together may claim.
	uploadMemoryBudget = 600 << 20
	// uploadCopies is how many times an upload's size is claimed for its copies in memory.
	uploadCopies = 3
	// uploadWait is how long an upload waits for its share.
	uploadWait = 60 * time.Second
	// uploadReadTime is how long the whole body may take to arrive.
	uploadReadTime = 10 * time.Minute
	// uploadsPerUser is how many uploads one person may have running at once.
	uploadsPerUser = 2
)

type uploadBudget struct {
	sem   *semaphore.Weighted
	total int64

	mu      sync.Mutex
	running map[string]int // by person
}

func newUploadBudget(total int64) *uploadBudget {
	return &uploadBudget{sem: semaphore.NewWeighted(total), total: total, running: map[string]int{}}
}

// weight is what a request with this body size claims: its copies, at least one megabyte and
// at most the whole budget (a request larger than that runs alone).
func (b *uploadBudget) weight(contentLength int64) int64 {
	return min(max(contentLength*uploadCopies, 1<<20), b.total)
}

// enter counts an upload of this person; false when they already have uploadsPerUser running.
func (b *uploadBudget) enter(person string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running[person] >= uploadsPerUser {
		return false
	}
	b.running[person]++
	return true
}

func (b *uploadBudget) leave(person string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running[person] <= 1 {
		delete(b.running, person)
		return
	}
	b.running[person]--
}

// wrap runs next once the request's share is free and gives it back afterwards.
func (b *uploadBudget) wrap(next http.Handler) http.Handler { return b.wrapWith(uploadWait, next) }

// wrapWith is wrap with its own wait.
func (b *uploadBudget) wrapWith(wait time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength < 0 {
			writeError(w, http.StatusLengthRequired, errLengthRequired)
			return
		}
		person := ""
		if p, ok := principalFrom(r.Context()); ok {
			person = p.UserID
		}
		if !b.enter(person) {
			w.Header().Set("Retry-After", "30")
			writeError(w, http.StatusTooManyRequests, errServerBusy)
			return
		}
		defer b.leave(person)

		weight := b.weight(r.ContentLength)
		ctx, cancel := context.WithTimeout(r.Context(), wait)
		defer cancel()
		if err := b.sem.Acquire(ctx, weight); err != nil {
			w.Header().Set("Retry-After", "30")
			writeError(w, http.StatusServiceUnavailable, errServerBusy)
			return
		}
		defer b.sem.Release(weight)

		// The server has no read timeout of its own (a large upload on a slow line is legitimate);
		// this one covers the body of this request only. Not every ResponseWriter supports it.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadReadTime))
		next.ServeHTTP(w, r)
	})
}
