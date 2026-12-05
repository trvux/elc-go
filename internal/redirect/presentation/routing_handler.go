package presentation

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/trvux/elc-go/internal/redirect/application"
)

// RegisterRoutingRoutes mounts the stream the web app takes its routing table from.
// Not for the public: the service is published on 127.0.0.1 only (docker-compose.yml).
func RegisterRoutingRoutes(r chi.Router, feed *application.RoutingFeed) {
	r.Get("/routing-stream", routingStream(feed))
}

// routingStream is a server-sent event stream: one "table" event per version.
func routingStream(feed *application.RoutingFeed) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tables, cancel := feed.Subscribe()
		defer cancel()

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		flusher := http.NewResponseController(w)
		if err := flusher.Flush(); err != nil {
			return
		}
		for {
			select {
			case <-r.Context().Done():
				return
			case table, open := <-tables:
				if !open {
					return
				}
				data, err := json.Marshal(table) // one line: JSON escapes newlines
				if err != nil {
					return
				}
				if _, err := fmt.Fprintf(w, "event: table\ndata: %s\n\n", data); err != nil {
					return
				}
				if err := flusher.Flush(); err != nil {
					return
				}
			}
		}
	}
}
