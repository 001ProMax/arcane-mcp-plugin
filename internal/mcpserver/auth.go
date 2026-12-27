package mcpserver

import (
	"net/http"
	"strings"
)

func RequestAPIKey(r *http.Request) string {
	provided := strings.TrimSpace(r.Header.Get("X-Api-Key"))
	if provided == "" {
		v := strings.TrimSpace(r.Header.Get("Authorization"))
		if len(v) > 7 && strings.EqualFold(v[:7], "Bearer ") {
			provided = strings.TrimSpace(v[7:])
		}
	}
	return provided
}
