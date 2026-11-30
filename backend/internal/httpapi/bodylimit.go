package httpapi

import (
	"errors"
	"net/http"
)

const (
	// multipartSlack is what a multipart body may carry beyond the file itself:
	// the other form fields (entities, relations) and the part boundaries.
	multipartSlack = 1 << 20
	// multipartMemory is how much of a multipart body is held in memory; the
	// rest of a large file is spooled to disk by net/http.
	multipartMemory = 8 << 20
)

// limitBody caps what a handler may read from the request. Past the cap reads
// fail with *http.MaxBytesError and the connection is closed, so an oversized
// upload is neither buffered nor spooled to the temp directory without end.
func limitBody(w http.ResponseWriter, r *http.Request, n int64) {
	r.Body = http.MaxBytesReader(w, r.Body, n)
}

// isBodyTooLarge reports whether err comes from a body that ran past limitBody.
func isBodyTooLarge(err error) bool {
	var tooLarge *http.MaxBytesError
	return errors.As(err, &tooLarge)
}

// failureStatus is the status for a coded failure: 413 for an upload past the
// limit, def otherwise.
func failureStatus(err error, def int) int {
	var c codedError
	if errors.As(err, &c) && c.apiErr == errUploadTooLarge {
		return http.StatusRequestEntityTooLarge
	}
	return def
}
