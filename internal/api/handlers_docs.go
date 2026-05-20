package api

import (
	_ "embed"
	"net/http"
)

// openAPISpec is the hand-written OpenAPI 3.1 contract for the /api/v1 surface,
// embedded at build time and served verbatim by handleOpenAPISpec.
//
//go:embed openapi.yaml
var openAPISpec []byte

// docsPage hosts Swagger UI: it loads the UI bundle from a CDN and points it at
// the embedded spec. Kept as a constant so the handler does no per-request work.
const docsPage = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Conference API reference</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css" />
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.ui = SwaggerUIBundle({
      url: "/api/v1/openapi.yaml",
      dom_id: "#swagger-ui",
      deepLinking: true,
    });
  </script>
</body>
</html>
`

// handleOpenAPISpec serves the raw OpenAPI document. It is public: an API
// contract is not a secret, and Swagger UI must be able to fetch it.
func (s *Server) handleOpenAPISpec(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	if _, err := w.Write(openAPISpec); err != nil {
		s.log.Error("write openapi spec", "err", err)
	}
}

// handleDocs serves the Swagger UI host page pointed at the spec above.
func (s *Server) handleDocs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if _, err := w.Write([]byte(docsPage)); err != nil {
		s.log.Error("write docs page", "err", err)
	}
}
