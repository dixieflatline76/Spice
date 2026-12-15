package wallpaper

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

type providerCooldownState struct {
	consecutiveFailures int
	openUntil           time.Time
}

// ProviderCooldownTracker maintains centralized, Engine-owned cooldown / circuit-breaker state
// per provider ID. Its mutex is completely independent and must never nest with wp.monMu, mc.mu, or store.mu.
type ProviderCooldownTracker struct {
	mu      sync.RWMutex
	states  map[string]providerCooldownState
	nowFunc func() time.Time
}

// NewProviderCooldownTracker creates a new Engine-level provider circuit-breaker tracker.
func NewProviderCooldownTracker() *ProviderCooldownTracker {
	return &ProviderCooldownTracker{
		states:  make(map[string]providerCooldownState),
		nowFunc: time.Now,
	}
}

func (t *ProviderCooldownTracker) now() time.Time {
	if t != nil && t.nowFunc != nil {
		return t.nowFunc()
	}
	return time.Now()
}

// IsOpen reports whether providerID is currently in a cooldown window.
func (t *ProviderCooldownTracker) IsOpen(providerID string) bool {
	if t == nil || providerID == "" {
		return false
	}
	now := t.now()
	t.mu.RLock()
	st, ok := t.states[providerID]
	t.mu.RUnlock()
	return ok && now.Before(st.openUntil)
}

// RemainingCooldown returns the time remaining in providerID's active cooldown window, or 0 if closed.
func (t *ProviderCooldownTracker) RemainingCooldown(providerID string) time.Duration {
	if t == nil || providerID == "" {
		return 0
	}
	now := t.now()
	t.mu.RLock()
	st, ok := t.states[providerID]
	t.mu.RUnlock()
	if !ok || !now.Before(st.openUntil) {
		return 0
	}
	return st.openUntil.Sub(now)
}

// RecordSuccess clears any accumulated failure streak for providerID once a request succeeds.
func (t *ProviderCooldownTracker) RecordSuccess(providerID string) {
	if t == nil || providerID == "" {
		return
	}
	now := t.now()
	t.mu.Lock()
	if st, ok := t.states[providerID]; ok && !now.Before(st.openUntil) {
		delete(t.states, providerID)
	}
	t.mu.Unlock()
}

// Reset clears cooldown and streak state for providerID.
func (t *ProviderCooldownTracker) Reset(providerID string) {
	if t == nil || providerID == "" {
		return
	}
	t.mu.Lock()
	delete(t.states, providerID)
	t.mu.Unlock()
}

// RecordHTTPFailure evaluates an upstream HTTP status code and trips cooldown either immediately
// (HTTP 429) or after consecutive upstream access/server failures (HTTP 401/403/5xx).
// Item-level 404/410 responses are ignored so a missing artwork never disables a provider.
func (t *ProviderCooldownTracker) RecordHTTPFailure(providerID string, statusCode int, retryAfterHeader string, tuning TuningConfig) (bool, time.Duration) {
	if t == nil || providerID == "" {
		return false, 0
	}

	immediateTrip := statusCode == http.StatusTooManyRequests
	countedFailure := immediateTrip ||
		statusCode == http.StatusForbidden ||
		statusCode == http.StatusUnauthorized ||
		statusCode >= http.StatusInternalServerError
	if !countedFailure {
		return false, 0
	}

	cooldown := parseRetryAfterOrDefault(retryAfterHeader, tuning.effectiveProviderCooldownDuration())
	threshold := tuning.effectiveProviderFailureThreshold()
	if immediateTrip {
		threshold = 1
	}

	return t.incrementAndMaybeTrip(providerID, 1, threshold, cooldown)
}

// RecordFailureError classifies transport, timeout, stream truncation, and provider-returned errors.
// Cancelled caller contexts (e.g., Settings Apply or shutdown) are never counted against the provider.
func (t *ProviderCooldownTracker) RecordFailureError(providerID string, callerCtx context.Context, err error, tuning TuningConfig) (bool, time.Duration) {
	if t == nil || providerID == "" || err == nil {
		return false, 0
	}
	if callerCtx != nil && callerCtx.Err() != nil {
		return false, 0
	}
	if errors.Is(err, context.Canceled) {
		return false, 0
	}

	msg := strings.ToLower(err.Error())

	// Immediate 1-hit trip on 429 rate-limit responses
	if isHTTPStatus429Message(msg) {
		return t.incrementAndMaybeTrip(providerID, 1, 1, tuning.effectiveProviderCooldownDuration())
	}

	if !isUpstreamFailureError(err, msg) {
		return false, 0
	}

	failureCount := 1
	var batchErr *provider.UpstreamBatchError
	if errors.As(err, &batchErr) && batchErr != nil && batchErr.Count > 1 {
		failureCount = batchErr.Count
	}

	return t.incrementAndMaybeTrip(
		providerID,
		failureCount,
		tuning.effectiveProviderFailureThreshold(),
		tuning.effectiveProviderCooldownDuration(),
	)
}

func isHTTPStatus429Message(msg string) bool {
	return strings.Contains(msg, "too many requests") ||
		strings.Contains(msg, "429 too many") ||
		hasPrefixedStatusCode(msg, "429")
}

func isUpstreamFailureError(err error, msg string) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if strings.Contains(msg, "timeout") ||
		strings.Contains(msg, "unexpected eof") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "forbidden") ||
		strings.Contains(msg, "unauthorized") ||
		strings.Contains(msg, "internal server error") ||
		strings.Contains(msg, "bad gateway") ||
		strings.Contains(msg, "service unavailable") ||
		strings.Contains(msg, "gateway timeout") {
		return true
	}
	for _, code := range []string{"401", "403", "500", "502", "503", "504"} {
		if hasPrefixedStatusCode(msg, code) {
			return true
		}
	}
	return false
}

func hasPrefixedStatusCode(msg, code string) bool {
	prefixes := []string{
		"status " + code,
		"status: " + code,
		"status code " + code,
		"status code: " + code,
		"code " + code,
		"code: " + code,
		"http " + code,
		"(" + code + ")",
	}
	for _, token := range prefixes {
		idx := strings.Index(msg, token)
		if idx < 0 {
			continue
		}
		after := idx + len(token)
		if strings.HasSuffix(token, ")") || after >= len(msg) || (msg[after] < '0' || msg[after] > '9') {
			return true
		}
	}
	return false
}

func (t *ProviderCooldownTracker) incrementAndMaybeTrip(providerID string, count, threshold int, cooldown time.Duration) (bool, time.Duration) {
	if count < 1 {
		count = 1
	}
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()

	st := t.states[providerID]
	if now.Before(st.openUntil) {
		return false, st.openUntil.Sub(now)
	}

	st.consecutiveFailures += count
	if st.consecutiveFailures >= threshold {
		st.openUntil = now.Add(cooldown)
		st.consecutiveFailures = 0
		t.states[providerID] = st
		return true, cooldown
	}

	t.states[providerID] = st
	return false, 0
}

func parseRetryAfterOrDefault(retryAfter string, fallback time.Duration) time.Duration {
	retryAfter = strings.TrimSpace(retryAfter)
	if retryAfter != "" {
		if secs, err := strconv.Atoi(retryAfter); err == nil && secs > 0 {
			if secs > 86400 {
				secs = 86400
			}
			return time.Duration(secs) * time.Second
		}
	}
	return fallback
}

func (wp *Plugin) cooldownTracker() *ProviderCooldownTracker {
	wp.cooldownOnce.Do(func() {
		if wp.providerCooldowns == nil {
			wp.providerCooldowns = NewProviderCooldownTracker()
		}
	})
	return wp.providerCooldowns
}

func (wp *Plugin) activeTuning() TuningConfig {
	if wp != nil && wp.cfg != nil {
		return wp.cfg.GetTuning()
	}
	return DefaultTuningConfig()
}

func (wp *Plugin) isProviderThrottled(p provider.ImageProvider) bool {
	if p == nil {
		return false
	}
	if tp, ok := p.(provider.ThrottledProvider); ok && tp.IsThrottled() {
		return true
	}
	if wp == nil {
		return false
	}
	return wp.cooldownTracker().IsOpen(p.ID())
}

func (wp *Plugin) recordProviderSuccess(p provider.ImageProvider) {
	if wp == nil || p == nil {
		return
	}
	wp.cooldownTracker().RecordSuccess(p.ID())
}

func (wp *Plugin) recordProviderHTTPStatus(p provider.ImageProvider, statusCode int, retryAfter string) {
	if wp == nil || p == nil {
		return
	}
	if tripped, dur := wp.cooldownTracker().RecordHTTPFailure(p.ID(), statusCode, retryAfter, wp.activeTuning()); tripped {
		log.Printf("[Cooldown] Provider %s entered cooldown for %v after HTTP %d.", p.ID(), dur.Round(time.Second), statusCode)
	}
}

func (wp *Plugin) recordProviderError(p provider.ImageProvider, callerCtx context.Context, err error) {
	if wp == nil || p == nil || err == nil {
		return
	}
	if tripped, dur := wp.cooldownTracker().RecordFailureError(p.ID(), callerCtx, err, wp.activeTuning()); tripped {
		log.Printf("[Cooldown] Provider %s entered cooldown for %v after repeated upstream failures (%v).", p.ID(), dur.Round(time.Second), err)
	}
}
