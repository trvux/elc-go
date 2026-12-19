package presentation

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/u-huey/elc-go/internal/redirect/application"
)

// RegisterRoutingRoutes mounts the stream the web app takes its routing table from.
// Not for the public: the service is published on 127.0.0.1 only (docker-compose.yml).
// A heartbeat tells the client the connection is alive, not that the table is fresh.
func RegisterRoutingRoutes(r chi.Router, feed *application.RoutingFeed, heartbeat, writeTimeout time.Duration) {
	r.Get("/routing-stream", routingStream(feed, heartbeat, writeTimeout))
}

// routingStream is a server-sent event stream: one "table" event per version, and a
// comment line every heartbeat.
func routingStream(feed *application.RoutingFeed, heartbeat, writeTimeout time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// have is the table version the web app holds; anything else counts as "unknown".
		tables, held, cancel := feed.SubscribeHolding(r.URL.Query().Get("have"))
		defer cancel()
		sent := "" // the last version written; the next heartbeat that goes through says it arrived

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		control := http.NewResponseController(w)
		// A client that stops reading must not hold this goroutine for ever. The
		// deadline covers one write only: the stream itself has no end.
		send := func(frame string) bool {
			if err := control.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
				return false
			}
			if _, err := io.WriteString(w, frame); err != nil {
				return false
			}
			if err := control.Flush(); err != nil {
				return false
			}
			return control.SetWriteDeadline(time.Time{}) == nil
		}
		if !send("") {
			return
		}
		beat := time.NewTicker(heartbeat)
		defer beat.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-beat.C:
				if !send(": ping\n\n") {
					return
				}
				if sent != "" {
					held(sent)
				}
			case table, open := <-tables:
				if !open {
					return
				}
				data, err := json.Marshal(table) // one line: JSON escapes newlines
				if err != nil || !send(fmt.Sprintf("event: table\ndata: %s\n\n", data)) {
					return
				}
				sent = table.Version
			}
		}
	}
}
