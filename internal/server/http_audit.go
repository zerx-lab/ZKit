package server

import (
	"net/http"
	"time"

	"github.com/zerx-lab/zkit/internal/clientip"
	"github.com/zerx-lab/zkit/internal/model"
)

// HTTP imports and uploads bypass Connect. Capture only the authenticated
// actor, operation and response status, never multipart data or credentials.
func (log *opLogWriter) httpWrite(w http.ResponseWriter, r *http.Request, userID uint64, method string) (*auditResponse, func()) {
	start := time.Now()
	response := &auditResponse{ResponseWriter: w, status: http.StatusOK}
	return response, func() {
		status, message := "ok", ""
		failure := recover()
		switch {
		case failure != nil:
			status, message = "panic", "internal error"
		case response.status >= 400:
			status, message = "error", http.StatusText(response.status)
		case response.partial:
			status = "partial"
		}
		log.enqueue(model.OperationLog{
			CreatedAt: time.Now(), Procedure: r.URL.Path, Method: method, UserID: userID,
			IP: clientip.FromContext(r.Context()), UserAgent: r.UserAgent(), LatencyMS: time.Since(start).Milliseconds(),
			Status: status, Error: message, Detail: response.detail,
		})
		if failure != nil {
			panic(failure)
		}
	}
}

type auditResponse struct {
	http.ResponseWriter
	status  int
	partial bool
	detail  string
}

func (w *auditResponse) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}
