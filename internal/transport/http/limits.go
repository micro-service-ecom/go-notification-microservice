package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
)

func bodyTooLarge(w http.ResponseWriter, limit int64) {
	size := fmt.Sprintf("%d bytes", limit)
	if limit%1024 == 0 {
		size = fmt.Sprintf("%d KiB", limit/1024)
	}
	writeError(w, 413, "The request body exceeds the maximum allowed size of "+size+".", nil)
}

// Guard bounds concurrent work and request body size before authentication.
func Guard(slots chan struct{}, limit int64, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			markReason(w, "overload")
			fail(w, 503)
			return
		}
		if r.ContentLength > limit {
			bodyTooLarge(w, limit)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next(w, r)
	}
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(r.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		bodyTooLarge(w, tooLarge.Limit)
		return nil, false
	}
	if err != nil {
		writeError(w, 400, "Could not read the request body.", nil)
		return nil, false
	}
	return body, true
}
