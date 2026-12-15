package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	restartNoticePath    = "/internal/api/v1/gateway-restart"
	restartNoticeTimeout = 2 * time.Second
)

// NotifyRestart tells the router that this gateway is about to cut its open
// requests, so the router can end their streams first. It takes at most
// restartNoticeTimeout.
func NotifyRestart(ctx context.Context) error {
	baseURL := downstreamBaseURL()
	if baseURL == "" {
		return errors.New("missing DOWNSTREAM_BASE_URL")
	}
	body, err := json.Marshal(map[string]string{"instance": instanceID})
	if err != nil {
		return fmt.Errorf("encode restart notice: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, restartNoticeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+restartNoticePath, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build restart notice: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if err := attachGatewayAuthentication(req); err != nil {
		return err
	}

	// A redirect is not followed: it would send the secret somewhere else.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("send restart notice: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("restart notice: router answered %d", resp.StatusCode)
	}
	return nil
}
