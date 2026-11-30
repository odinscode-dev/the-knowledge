package httpapi

import "net/http"

// pathIDKeys are the route wildcards that hold a row id (a UUID). A value that
// is not one cannot name anything, and handing it to a `$1::uuid` cast would
// end in a database error and a 500 for what is a caller's typo.
var pathIDKeys = []string{"id", "attachmentId", "deptId", "groupId"}

// pathIDMiddleware answers a request whose id wildcards are not UUIDs with the
// same 404 as an unknown route, before any handler runs. The route has been
// matched when this runs, so r.PathValue is filled.
func pathIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, key := range pathIDKeys {
			if v := r.PathValue(key); v != "" && !uuidPattern.MatchString(v) {
				writeError(w, http.StatusNotFound, errEndpointNotFound)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// validIDs reports whether every id is a UUID. A body field that names a row goes into a `$1::uuid`
// cast just like a path wildcard; one that is not an id would end in a database error and a 500
// for what is a caller's typo.
func validIDs(ids ...string) bool {
	for _, id := range ids {
		if !uuidPattern.MatchString(id) {
			return false
		}
	}
	return true
}
