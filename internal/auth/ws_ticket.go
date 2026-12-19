package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	defaultTicketTTL = 30 * time.Second
	maxActiveTickets = 64
)

type wsTicket struct {
	user      User
	expiresAt time.Time
}

// DevBypass reports whether local auth bypass is enabled.
func (v *Verifier) DevBypass() bool {
	return v.devBypass
}

// IssueWSTicket creates a short-lived, single-use token for WebSocket handshakes.
func (v *Verifier) IssueWSTicket(user User) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)

	now := v.now()
	ttl := v.ticketTTL
	if ttl <= 0 {
		ttl = defaultTicketTTL
	}

	v.ticketMu.Lock()
	defer v.ticketMu.Unlock()

	if v.tickets == nil {
		v.tickets = make(map[string]wsTicket)
	}
	for k, entry := range v.tickets {
		if now.After(entry.expiresAt) {
			delete(v.tickets, k)
		}
	}
	if len(v.tickets) >= maxActiveTickets {
		var oldestKey string
		var oldestExp time.Time
		for k, entry := range v.tickets {
			if oldestKey == "" || entry.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = entry.expiresAt
			}
		}
		if oldestKey != "" {
			delete(v.tickets, oldestKey)
		}
	}

	v.tickets[token] = wsTicket{
		user:      user,
		expiresAt: now.Add(ttl),
	}
	return token, nil
}

// ConsumeWSTicket validates and invalidates a single-use WebSocket ticket.
func (v *Verifier) ConsumeWSTicket(token string) (User, error) {
	if v.devBypass {
		return v.Verify("")
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return User{}, ErrMissingInitData
	}

	now := v.now()
	v.ticketMu.Lock()
	entry, ok := v.tickets[token]
	if ok {
		delete(v.tickets, token)
	}
	v.ticketMu.Unlock()

	if !ok {
		return User{}, ErrInvalidInitData
	}
	if now.After(entry.expiresAt) {
		return User{}, ErrExpiredInitData
	}
	if entry.user.ID != v.adminID {
		return User{}, ErrForbiddenUser
	}
	return entry.user, nil
}

// WSMiddleware authenticates WebSocket upgrades via single-use ?ticket= or Telegram initData.
func (v *Verifier) WSMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var (
			user User
			err  error
		)
		if ticket := strings.TrimSpace(r.URL.Query().Get("ticket")); ticket != "" {
			user, err = v.ConsumeWSTicket(ticket)
		} else {
			user, err = v.Verify(extractInitData(r))
		}
		if err != nil {
			status := http.StatusUnauthorized
			if errors.Is(err, ErrForbiddenUser) {
				status = http.StatusForbidden
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}

		ctx := context.WithValue(r.Context(), userContextKey{}, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
