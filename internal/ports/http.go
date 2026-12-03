package ports

// HTTP methods and status codes the application layers name in their results. They equal the
// values of net/http, so internal/linking and internal/voice need no HTTP package at all; the
// architecture rules forbid them one. A test of the HTTP adapter
// (internal/adapters/httpserver) pins the values against net/http.
const (
	MethodGet  = "GET"
	MethodPost = "POST"

	StatusOK                  = 200
	StatusFound               = 302
	StatusSeeOther            = 303
	StatusBadRequest          = 400
	StatusNotFound            = 404
	StatusInternalServerError = 500
	StatusBadGateway          = 502
	StatusServiceUnavailable  = 503
)
