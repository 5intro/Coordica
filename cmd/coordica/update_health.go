package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"coordica/internal/domain"
)

// Check the actual bound local console before admitting work, not merely a
// process PID or a file produced by an earlier generation.
func supervisedCenterHealth(ctx context.Context, address string) error {
	limit, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("health redirect rejected") }}
	for {
		req, err := http.NewRequestWithContext(limit, http.MethodGet, "http://"+address+"/healthz", nil)
		if err != nil {
			return err
		}
		response, err := client.Do(req)
		if err == nil {
			var health domain.CenterHealth
			err = json.NewDecoder(response.Body).Decode(&health)
			response.Body.Close()
			if response.StatusCode == 200 && err == nil && health.Status == "ok" && health.APIVersion == domain.APIVersion {
				return nil
			}
		}
		select {
		case <-limit.Done():
			return errors.New("supervised Center health not confirmed")
		case <-time.After(50 * time.Millisecond):
		}
	}
}
