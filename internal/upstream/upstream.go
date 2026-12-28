package upstream

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/001ProMax/arcane-mcp-plugin/internal/openapi"
)

// Shared clients keep idle connections alive between calls, so successive
// Arcane requests reuse the same pool instead of opening a new one.
var arcaneClient = &http.Client{Timeout: 2 * time.Minute}

const maxResponseBytes = 16 << 20

// callOperation performs one Arcane API request for an operation, binding the
// arguments to path, query and body. The caller's API key is forwarded as-is.
func Call(ctx context.Context, base, apiKey string, op openapi.Operation, args map[string]any) ([]byte, int, string, error) {
	baseURL, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Host == "" {
		return nil, 0, "", errors.New("arcaneBaseURL must be an absolute http(s) URL")
	}
	pathValues := make(map[string]string, len(op.Parameters))
	query := url.Values{}
	for _, p := range op.Parameters {
		name, _ := p["name"].(string)
		where, _ := p["in"].(string)
		value, found := args[name]
		if !found {
			continue
		}
		switch where {
		case "path":
			pathValues[name] = fmt.Sprint(value)
		case "query":
			if values, ok := value.([]any); ok {
				for _, item := range values {
					query.Add(name, fmt.Sprint(item))
				}
			} else {
				query.Add(name, fmt.Sprint(value))
			}
		}
	}
	operationPath := op.Path
	for name, value := range pathValues {
		operationPath = strings.ReplaceAll(operationPath, "{"+name+"}", url.PathEscape(value))
	}
	if strings.Contains(operationPath, "{") {
		return nil, 0, "", errors.New("missing required path parameter")
	}

	// operationPath is already escaped. Path must hold the decoded form and
	// RawPath the escaped one, or URL.String escapes the values a second time.
	endpoint := *baseURL
	endpoint.RawPath = strings.TrimRight(baseURL.EscapedPath(), "/") + strings.TrimRight(op.BasePath, "/") + "/" + strings.TrimLeft(operationPath, "/")
	endpoint.Path, err = url.PathUnescape(endpoint.RawPath)
	if err != nil {
		return nil, 0, "", fmt.Errorf("invalid request path: %w", err)
	}
	endpoint.RawQuery = query.Encode()

	body, bodyContentType, err := encodeBody(op, args)
	if err != nil {
		return nil, 0, "", err
	}
	request, err := http.NewRequestWithContext(ctx, op.Method, endpoint.String(), body)
	if err != nil {
		return nil, 0, "", err
	}
	request.Header.Set("X-Api-Key", apiKey)
	if bodyContentType != "" {
		request.Header.Set("Content-Type", bodyContentType)
	}

	response, err := arcaneClient.Do(request)
	if err != nil {
		return nil, 0, "", fmt.Errorf("Arcane API request failed: %w", err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return nil, response.StatusCode, response.Header.Get("Content-Type"), err
	}
	return payload, response.StatusCode, response.Header.Get("Content-Type"), nil
}

// encodeBody builds the request body once, returning the reader and the content
// type that goes with it.
func encodeBody(op openapi.Operation, args map[string]any) (io.Reader, string, error) {
	value, ok := args["body"]
	if !ok {
		return nil, "", nil
	}
	if op.BodyContentType == "multipart/form-data" {
		body, contentType, err := multipartBody(value)
		if err != nil {
			return nil, "", fmt.Errorf("encode request body: %w", err)
		}
		return body, contentType, nil
	}
	body, err := buildRequestBody(value, op.BodyContentType)
	if err != nil {
		return nil, "", fmt.Errorf("encode request body: %w", err)
	}
	contentType := op.BodyContentType
	if contentType == "" {
		contentType = "application/json"
	}
	return body, contentType, nil
}

func multipartBody(value any) (io.Reader, string, error) {
	fields, ok := value.(map[string]any)
	if !ok {
		return nil, "", errors.New("multipart body must be an object")
	}
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	for name, raw := range fields {
		if file, ok := raw.(map[string]any); ok {
			filename, _ := file["filename"].(string)
			encoded, _ := file["dataBase64"].(string)
			if filename != "" && encoded != "" {
				data, err := base64.StdEncoding.DecodeString(encoded)
				if err != nil {
					return nil, "", fmt.Errorf("invalid base64 in multipart field %q", name)
				}
				part, err := writer.CreateFormFile(name, filename)
				if err != nil {
					return nil, "", err
				}
				if _, err := part.Write(data); err != nil {
					return nil, "", err
				}
				continue
			}
		}
		if err := writer.WriteField(name, fmt.Sprint(raw)); err != nil {
			return nil, "", err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return bytes.NewReader(buffer.Bytes()), writer.FormDataContentType(), nil
}

func buildRequestBody(value any, contentType string) (io.Reader, error) {
	if value == nil {
		return nil, nil
	}
	if strings.HasPrefix(strings.ToLower(contentType), "application/x-www-form-urlencoded") {
		fields, ok := value.(map[string]any)
		if !ok {
			return nil, errors.New("urlencoded body must be an object")
		}
		values := url.Values{}
		for key, item := range fields {
			values.Set(key, fmt.Sprint(item))
		}
		return strings.NewReader(values.Encode()), nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(encoded), nil
}
