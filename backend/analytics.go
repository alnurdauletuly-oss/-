package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"time"
)

type analyticsForwarder struct {
	endpoint string
	client   http.Client
	slots    chan struct{}
}

type analyticsEvent struct {
	ID          string `json:"id"`
	Visitor     string `json:"visitor"`
	Visit       string `json:"visit"`
	Site        string `json:"site"`
	Section     string `json:"section"`
	Kind        string `json:"kind"`
	Seconds     int    `json:"seconds"`
	Bridge      string `json:"bridge"`
	Device      string `json:"device"`
	Source      string `json:"source"`
	Occurred    int64  `json:"occurred"`
	SignedIn    bool   `json:"signedIn,omitempty"`
	UTMSource   string `json:"utmSource,omitempty"`
	UTMCampaign string `json:"utmCampaign,omitempty"`
	UTMContent  string `json:"utmContent,omitempty"`
}

type analyticsBatch struct {
	Events []analyticsEvent `json:"events"`
}

var campaignSlug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

var clientUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func newAnalyticsForwarder(rawURL string, local bool) (*analyticsForwarder, error) {
	if rawURL == "" {
		return nil, nil
	}
	endpoint, err := url.Parse(rawURL)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil ||
		endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
		return nil, errors.New("invalid JOSPAT_ANALYTICS_URL")
	}
	if endpoint.Scheme != "https" {
		ip := net.ParseIP(endpoint.Hostname())
		if !local || endpoint.Scheme != "http" || ip == nil || !ip.IsLoopback() {
			return nil, errors.New("JOSPAT_ANALYTICS_URL requires HTTPS or a local preview collector")
		}
	}
	return &analyticsForwarder{
		endpoint: endpoint.String(),
		client: http.Client{
			Timeout:       4 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		slots: make(chan struct{}, 8),
	}, nil
}

func (event analyticsEvent) valid(now time.Time) bool {
	for _, field := range []string{event.UTMSource, event.UTMCampaign, event.UTMContent} {
		if field != "" && !campaignSlug.MatchString(field) {
			return false
		}
	}
	if !clientUUID.MatchString(event.ID) || !clientUUID.MatchString(event.Visitor) || !clientUUID.MatchString(event.Visit) ||
		!slices.Contains([]string{"phone", "tablet", "desktop"}, event.Device) ||
		!analyticsSource(event.Source) ||
		event.Occurred < now.Add(-24*time.Hour).UnixMilli() || event.Occurred > now.Add(10*time.Minute).UnixMilli() {
		return false
	}
	switch event.Site {
	case "landing":
		if event.SignedIn || event.Section != "landing" || !slices.Contains([]string{"arrive", "active", "launch", "runtime_error"}, event.Kind) {
			return false
		}
	case "app":
		if !slices.Contains([]string{"home", "tasks", "calendar", "habits", "goals", "focus", "notes", "journal",
			"mind", "analytics", "sections", "support", "avoidance", "other"}, event.Section) ||
			!slices.Contains([]string{"arrive", "active", "join", "view", "ready_with_account", "runtime_error", "save_error",
				"task_created", "habit_done", "goal_created", "focus_finished", "calendar_saved", "mind_saved"}, event.Kind) {
			return false
		}
	default:
		return false
	}
	if event.Kind == "ready_with_account" && !event.SignedIn {
		return false
	}
	if event.Kind == "active" {
		return event.Seconds >= 1 && event.Seconds <= 60 && event.Bridge == ""
	}
	if event.Kind == "launch" || event.Kind == "join" {
		return event.Seconds == 0 && clientUUID.MatchString(event.Bridge)
	}
	return event.Seconds == 0 && event.Bridge == ""
}

func (f *analyticsForwarder) receive(w http.ResponseWriter, r *http.Request) {
	batch, ok := readAnalyticsBatch(w, r)
	if !ok {
		return
	}
	select {
	case f.slots <- struct{}{}:
		defer func() { <-f.slots }()
	default:
		fail(w, http.StatusServiceUnavailable, "analytics_unavailable")
		return
	}

	body, err := json.Marshal(batch)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "analytics_unavailable")
		return
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodPost, f.endpoint, bytes.NewReader(body))
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "analytics_unavailable")
		return
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := f.client.Do(request)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "analytics_unavailable")
		return
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	switch {
	case response.StatusCode >= 200 && response.StatusCode < 300:
		w.WriteHeader(http.StatusNoContent)
	case response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnprocessableEntity:
		fail(w, http.StatusBadRequest, "analytics_rejected")
	default:
		fail(w, http.StatusServiceUnavailable, "analytics_unavailable")
	}
}

func readAnalyticsBatch(w http.ResponseWriter, r *http.Request) (analyticsBatch, bool) {
	var batch analyticsBatch
	if r.Header.Get("Sec-GPC") == "1" || r.Header.Get("DNT") == "1" {
		w.WriteHeader(http.StatusNoContent)
		return batch, false
	}
	if !readJSON(w, r, &batch) {
		return batch, false
	}
	if len(batch.Events) == 0 || len(batch.Events) > 20 {
		fail(w, http.StatusBadRequest, "invalid_analytics_batch")
		return batch, false
	}
	now := time.Now()
	for _, event := range batch.Events {
		if !event.valid(now) {
			fail(w, http.StatusBadRequest, "invalid_analytics_event")
			return batch, false
		}
	}
	return batch, true
}
