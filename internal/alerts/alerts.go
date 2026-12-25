// Package alerts delivers rule-match notifications to an operator's chat channel.
package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const queueSize = 64

var (
	slackPath   = regexp.MustCompile(`^/services/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+$`)
	discordPath = regexp.MustCompile(`^/api/webhooks/[0-9]+/[A-Za-z0-9_-]+$`)
)

type Config struct {
	endpoint string
	discord  bool
	ruleIDs  map[int64]struct{}
}

func (c Config) Enabled() bool { return c.endpoint != "" }

func ParseConfig(endpoint, ruleIDs string) (Config, error) {
	if endpoint == "" && ruleIDs == "" {
		return Config{}, nil
	}
	if endpoint == "" || ruleIDs == "" {
		return Config{}, errors.New("KNOCK_RULE_WEBHOOK_URL and KNOCK_RULE_WEBHOOK_IDS must be set together")
	}
	invalidURL := errors.New("KNOCK_RULE_WEBHOOK_URL must be a Slack or Discord incoming webhook HTTPS URL")
	dest, err := url.Parse(endpoint)
	if err != nil || dest.Scheme != "https" || dest.User != nil || dest.RawPath != "" || strings.ContainsAny(endpoint, "?#") {
		return Config{}, invalidURL
	}
	switch dest.Host {
	case "hooks.slack.com", "hooks.slack-gov.com":
		if !slackPath.MatchString(dest.Path) {
			return Config{}, invalidURL
		}
	case "discord.com":
		if !discordPath.MatchString(dest.Path) {
			return Config{}, invalidURL
		}
		dest.RawQuery = "wait=true"
	default:
		return Config{}, invalidURL
	}
	ids := make(map[int64]struct{})
	for part := range strings.SplitSeq(ruleIDs, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || id <= 0 {
			return Config{}, errors.New("KNOCK_RULE_WEBHOOK_IDS must contain comma-separated positive rule IDs")
		}
		ids[id] = struct{}{}
	}
	return Config{endpoint: dest.String(), discord: dest.Host == "discord.com", ruleIDs: ids}, nil
}

type match struct {
	ruleID   int64
	eventID  int64
	protocol string
}

type Dispatcher struct {
	config  Config
	client  *http.Client
	logger  *slog.Logger
	queue   chan match
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	dropped atomic.Uint64
}

func Start(ctx context.Context, config Config, logger *slog.Logger) *Dispatcher {
	return start(ctx, config, logger, &http.Transport{
		MaxConnsPerHost:        1,
		IdleConnTimeout:        30 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
	})
}

func start(ctx context.Context, config Config, logger *slog.Logger, transport http.RoundTripper) *Dispatcher {
	ctx, cancel := context.WithCancel(ctx)
	d := &Dispatcher{
		config: config,
		logger: logger,
		client: &http.Client{
			Transport: transport,
			Timeout:   5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		queue:  make(chan match, queueSize),
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	go d.run()
	return d
}

func (d *Dispatcher) Close() {
	d.cancel()
	<-d.done
}

func (d *Dispatcher) Notify(ruleID, eventID int64, protocol string) {
	if _, enabled := d.config.ruleIDs[ruleID]; !enabled || d.ctx.Err() != nil {
		return
	}
	select {
	case d.queue <- match{ruleID: ruleID, eventID: eventID, protocol: protocol}:
	default:
		d.dropped.Add(1)
	}
}

func (d *Dispatcher) run() {
	defer close(d.done)
	defer d.client.CloseIdleConnections()
	for d.ctx.Err() == nil {
		select {
		case <-d.ctx.Done():
			return
		case item := <-d.queue:
			if d.ctx.Err() != nil {
				return
			}
			if dropped := d.dropped.Swap(0); dropped > 0 {
				d.logger.Warn("rule webhook queue full; alerts skipped", "skipped", dropped)
			}
			if err := d.send(item); err != nil && d.ctx.Err() == nil {
				d.logger.Warn("rule webhook delivery failed", "error", err, "rule_id", item.ruleID, "event_id", item.eventID)
			}
			timer := time.NewTimer(time.Second)
			select {
			case <-d.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}

func (d *Dispatcher) send(item match) error {
	message := fmt.Sprintf("Knock rule #%d matched %s interaction #%d.", item.ruleID, item.protocol, item.eventID)
	var payload any = struct {
		Text string `json:"text"`
	}{Text: message}
	if d.config.discord {
		payload = struct {
			Content         string              `json:"content"`
			AllowedMentions map[string][]string `json:"allowed_mentions"`
		}{Content: message, AllowedMentions: map[string][]string{"parse": {}}}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New("could not encode webhook request")
	}
	req, err := http.NewRequestWithContext(d.ctx, http.MethodPost, d.config.endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("could not create webhook request")
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := d.client.Do(req)
	if err != nil {
		// The HTTP client's error can include the secret endpoint.
		return errors.New("webhook request failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", response.StatusCode)
	}
	// Drain small successful responses so the next alert can reuse the connection.
	_, _ = io.CopyN(io.Discard, response.Body, 4<<10)
	return nil
}
