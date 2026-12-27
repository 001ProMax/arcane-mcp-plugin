package openapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

const maxDocumentBytes = 16 << 20

// client is shared so keep-alive connections are reused between reloads.
var client = &http.Client{Timeout: 30 * time.Second}

// Fetch reads and parses the instance's OpenAPI document. The route requires no
// credentials, so no API key is sent.
func Fetch(ctx context.Context, base string) ([]Operation, error) {
	if base == "" {
		return nil, errors.New("plugins.<id>.config.arcaneBaseURL is not configured")
	}
	baseURL, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Host == "" {
		return nil, errors.New("arcaneBaseURL must be an absolute http(s) URL")
	}
	endpoint := *baseURL
	endpoint.Path = path.Join(baseURL.Path, "/api/openapi.json")
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetch Arcane OpenAPI: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch Arcane OpenAPI: HTTP %d", response.StatusCode)
	}
	var document map[string]any
	if err := json.NewDecoder(io.LimitReader(response.Body, maxDocumentBytes)).Decode(&document); err != nil {
		return nil, fmt.Errorf("decode Arcane OpenAPI: %w", err)
	}
	return Parse(document), nil
}
