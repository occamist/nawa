package handlers

import (
	"fmt"
	"net/http"
)

// writeSSEData writes payload as a single Server-Sent Events "data" field and flushes it.
func writeSSEData(w http.ResponseWriter, f http.Flusher, payload []byte) error {
	if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
		return fmt.Errorf("failed to write SSE data: %w", err)
	}
	f.Flush()
	return nil
}

// writeSSEKeepAlive writes a comment line. Clients ignore it, but it keeps proxies from closing an idle connection.
func writeSSEKeepAlive(w http.ResponseWriter, f http.Flusher) error {
	if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
		return fmt.Errorf("failed to write SSE keep-alive: %w", err)
	}
	f.Flush()
	return nil
}
