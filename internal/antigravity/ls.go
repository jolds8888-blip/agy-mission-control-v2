package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Conversation captures a compact view of an Antigravity Language Server conversation.
type Conversation struct {
	ID          string `json:"id"`
	Annotations struct {
		Title    string   `json:"title"`
		Pinned   bool     `json:"pinned"`
		Starred  bool     `json:"starred"`
		Archived bool     `json:"archived"`
		Tags     []string `json:"tags"`
	} `json:"annotations"`
	Metadata struct {
		ProjectID string `json:"projectId"`
	} `json:"metadata"`
	State struct {
		Summary    string `json:"summary"`
		RunState   string `json:"runState"`
		UpdateTime string `json:"updateTime"`
	} `json:"state"`
}

// LSClient talks to the local Antigravity Language Server ConversationService (Connect HTTP+JSON).
type LSClient struct {
	HTTP *http.Client
}

// NewLSClient creates a ConversationService HTTP client.
func NewLSClient() *LSClient {
	return &LSClient{
		HTTP: &http.Client{Timeout: 8 * time.Second},
	}
}

// ListConversations fetches recent interactive conversations from the local LS endpoint.
func (c *LSClient) ListConversations(ctx context.Context, addr, csrfToken string, pageSize int) ([]Conversation, error) {
	if pageSize <= 0 {
		pageSize = 10
	}
	raw, err := c.call(ctx, addr, csrfToken, "ListConversations", map[string]any{
		"pageSize":        pageSize,
		"includeArchived": false,
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Conversations []Conversation `json:"conversations"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Conversations, nil
}

// CreateConversation starts a new Antigravity conversation with an initial prompt.
func (c *LSClient) CreateConversation(ctx context.Context, addr, csrfToken, projectID, title, prompt string) (Conversation, error) {
	body := map[string]any{
		"model": "flash",
		"tags":  []string{"telegram-director"},
		"prompt": []map[string]string{
			{"text": prompt},
		},
	}
	if projectID != "" {
		body["projectId"] = projectID
	}
	if title != "" {
		body["title"] = title
	}
	raw, err := c.call(ctx, addr, csrfToken, "CreateConversation", body)
	if err != nil {
		return Conversation{}, err
	}
	var resp struct {
		Conversation Conversation `json:"conversation"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return Conversation{}, err
	}
	return resp.Conversation, nil
}

func (c *LSClient) call(ctx context.Context, addr, csrfToken, method string, payload any) (json.RawMessage, error) {
	addr = strings.TrimSpace(addr)
	addr = strings.TrimPrefix(addr, "http://")
	addr = strings.TrimPrefix(addr, "https://")
	if addr == "" || csrfToken == "" {
		return nil, fmt.Errorf("Antigravity Language Server address or CSRF token is not cached yet")
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("http://%s/product.v1.ConversationService/%s", addr, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("x-antigravity-csrf-token", csrfToken)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ConversationService.%s HTTP %d: %s", method, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}
