// Package documents provides a REST API client for the Library document
// service. It allows services to list, read, create, update, and delete
// knowledge-base documents over HTTP using the same HMAC signing as other
// greyhound service-to-service clients.
package documents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/granitesolutions-io/greyhound/security"
)

// Document holds metadata for a knowledge-base document.
type Document struct {
	Category    string   `json:"category"`
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Type        string   `json:"type,omitempty"`
	Author      string   `json:"author,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	CreatedAt   string   `json:"createdAt"`
	UpdatedAt   string   `json:"updatedAt"`
}

// Client is an HTTP client for the Library document service API.
type Client struct {
	baseURL   string
	client    *http.Client
	token     string // optional bearer token for authenticated requests
	accountID string // optional account ID for service-to-service scoping
}

// LibraryURL returns the library service URL for the given environment.
func LibraryURL(environment string) string {
	switch strings.ToLower(strings.TrimSpace(environment)) {
	case "prod", "production":
		return "https://library.granitesolutions.io"
	default:
		return "https://library.granitesolutions.dev"
	}
}

// New creates a new documents client pointing at the given base URL.
func New(baseURL string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

// Connect creates a new documents client using the default library URL for
// the given environment. If url is non-empty, it overrides the environment-
// based default.
func Connect(environment, url string) *Client {
	if url == "" {
		url = LibraryURL(environment)
	}
	return New(url)
}

// WithToken returns a copy of the client that sends a Bearer token on every
// request. Use this for per-account scoped requests.
func (c *Client) WithToken(token string) *Client {
	return &Client{
		baseURL:   c.baseURL,
		client:    c.client,
		token:     token,
		accountID: c.accountID,
	}
}

// WithAccountID returns a copy of the client that sends an X-Account-ID header
// on every request. This is used for service-to-service calls where the caller
// is HMAC-authenticated and needs to specify the account context.
func (c *Client) WithAccountID(id string) *Client {
	return &Client{
		baseURL:   c.baseURL,
		client:    c.client,
		token:     c.token,
		accountID: id,
	}
}

// List returns documents, optionally filtered by category and/or tag.
func (c *Client) List(category, tag string) ([]*Document, error) {
	if c == nil {
		return nil, nil
	}

	params := url.Values{}
	if category != "" {
		params.Set("category", category)
	}
	if tag != "" {
		params.Set("tag", tag)
	}

	path := "/api/documents"
	if len(params) > 0 {
		path += "?" + params.Encode()
	}

	var result struct {
		Documents []*Document `json:"documents"`
	}
	if err := c.get(path, &result); err != nil {
		return nil, fmt.Errorf("listing documents: %w", err)
	}
	return result.Documents, nil
}

// Get returns a document's metadata and markdown content.
func (c *Client) Get(category, slug string) (*Document, string, error) {
	if c == nil {
		return nil, "", fmt.Errorf("client not configured")
	}

	path := fmt.Sprintf("/api/documents/%s/%s", category, slug)

	var result struct {
		Document *Document `json:"document"`
		Content  string    `json:"content"`
	}
	if err := c.get(path, &result); err != nil {
		return nil, "", fmt.Errorf("getting document %s/%s: %w", category, slug, err)
	}
	return result.Document, result.Content, nil
}

// Categories returns all unique category names.
func (c *Client) Categories() ([]string, error) {
	if c == nil {
		return nil, nil
	}

	var result struct {
		Categories []string `json:"categories"`
	}
	if err := c.get("/api/documents/categories", &result); err != nil {
		return nil, fmt.Errorf("listing categories: %w", err)
	}
	return result.Categories, nil
}

// Tags returns all tags with their usage counts.
func (c *Client) Tags() (map[string]int, error) {
	if c == nil {
		return nil, nil
	}

	var result struct {
		Tags map[string]int `json:"tags"`
	}
	if err := c.get("/api/documents/tags", &result); err != nil {
		return nil, fmt.Errorf("listing tags: %w", err)
	}
	return result.Tags, nil
}

// CreateInput holds the fields for creating a document.
type CreateInput struct {
	Document
	Content string `json:"content"`
}

// Create creates a new document.
func (c *Client) Create(input CreateInput) (*Document, error) {
	if c == nil {
		return nil, fmt.Errorf("client not configured")
	}

	var result struct {
		Status   string    `json:"status"`
		Document *Document `json:"document"`
	}
	if err := c.post("/api/documents", input, &result); err != nil {
		return nil, fmt.Errorf("creating document: %w", err)
	}
	return result.Document, nil
}

// UpdateInput holds the fields for updating a document.
type UpdateInput struct {
	Document
	Content string `json:"content"`
}

// Update updates an existing document.
func (c *Client) Update(category, slug string, input UpdateInput) (*Document, error) {
	if c == nil {
		return nil, fmt.Errorf("client not configured")
	}

	path := fmt.Sprintf("/api/documents/%s/%s", category, slug)

	var result struct {
		Status   string    `json:"status"`
		Document *Document `json:"document"`
	}
	if err := c.put(path, input, &result); err != nil {
		return nil, fmt.Errorf("updating document %s/%s: %w", category, slug, err)
	}
	return result.Document, nil
}

// Delete removes a document.
func (c *Client) Delete(category, slug string) error {
	if c == nil {
		return fmt.Errorf("client not configured")
	}

	path := fmt.Sprintf("/api/documents/%s/%s", category, slug)
	if err := c.delete(path); err != nil {
		return fmt.Errorf("deleting document %s/%s: %w", category, slug, err)
	}
	return nil
}

// --- HTTP helpers ---

func (c *Client) get(path string, result interface{}) error {
	return c.do(http.MethodGet, path, nil, result)
}

func (c *Client) post(path string, body, result interface{}) error {
	return c.do(http.MethodPost, path, body, result)
}

func (c *Client) put(path string, body, result interface{}) error {
	return c.do(http.MethodPut, path, body, result)
}

func (c *Client) delete(path string) error {
	return c.do(http.MethodDelete, path, nil, nil)
}

func (c *Client) do(method, path string, body, result interface{}) error {
	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshaling request: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	// Strip query params from path for signing (sign only the path portion)
	signPath := path
	if idx := strings.Index(path, "?"); idx >= 0 {
		signPath = path[:idx]
	}

	req, err := http.NewRequest(method, c.baseURL+path, bodyReader)
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	// Sign the request for service-to-service auth
	ts := time.Now().Unix()
	req.Header.Set("X-Timestamp", fmt.Sprintf("%d", ts))
	req.Header.Set("X-Signature", security.Sign(method, signPath, ts))

	// Add account ID for service-to-service scoping
	if c.accountID != "" {
		req.Header.Set("X-Account-ID", c.accountID)
	}

	// Add bearer token if configured
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(resp.Body)
		var errResp struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(respBody, &errResp) == nil && errResp.Error != "" {
			return fmt.Errorf("%s", errResp.Error)
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respBody))
	}

	if result != nil {
		if err := json.NewDecoder(resp.Body).Decode(result); err != nil {
			return fmt.Errorf("decoding response: %w", err)
		}
	}

	return nil
}
