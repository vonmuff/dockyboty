package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrMissingInitData = errors.New("missing telegram initData")
	ErrInvalidInitData = errors.New("invalid telegram initData")
	ErrExpiredInitData = errors.New("expired telegram initData")
	ErrForbiddenUser   = errors.New("user is not authorized")
)

// User represents the authenticated Telegram user extracted from initData.
type User struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name,omitempty"`
	Username  string `json:"username,omitempty"`
}

type userContextKey struct{}

// UserFromContext returns the authenticated user stored in ctx, if any.
func UserFromContext(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userContextKey{}).(User)
	return u, ok
}

// Verifier validates Telegram Mini App initData payloads and enforces ADMIN_ID.
type Verifier struct {
	botToken  string
	adminID   int64
	maxAge    time.Duration
	devBypass bool
	now       func() time.Time

	ticketMu  sync.Mutex
	ticketTTL time.Duration
	tickets   map[string]wsTicket
}

// NewVerifier constructs a Verifier. devBypass must only be enabled for local development.
func NewVerifier(botToken string, adminID int64, maxAge time.Duration, devBypass bool) *Verifier {
	if maxAge <= 0 {
		maxAge = 24 * time.Hour
	}
	return &Verifier{
		botToken:  botToken,
		adminID:   adminID,
		maxAge:    maxAge,
		devBypass: devBypass,
		now:       time.Now,
	}
}

// Verify validates raw Telegram WebApp initData and returns the authenticated User.
func (v *Verifier) Verify(initData string) (User, error) {
	if v.devBypass {
		id := v.adminID
		if id == 0 {
			id = 1
		}
		return User{ID: id, FirstName: "Dev", Username: "dev_bypass"}, nil
	}

	if strings.TrimSpace(initData) == "" {
		return User{}, ErrMissingInitData
	}

	values, err := url.ParseQuery(initData)
	if err != nil {
		return User{}, fmt.Errorf("%w: parse query: %v", ErrInvalidInitData, err)
	}

	hashHex := values.Get("hash")
	if hashHex == "" {
		return User{}, fmt.Errorf("%w: missing hash", ErrInvalidInitData)
	}
	providedHash, err := hex.DecodeString(hashHex)
	if err != nil {
		return User{}, fmt.Errorf("%w: invalid hash hex", ErrInvalidInitData)
	}

	keys := make([]string, 0, len(values))
	for k := range values {
		if k == "hash" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(values.Get(k))
	}

	// secret_key = HMAC_SHA256("WebAppData", bot_token)
	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(v.botToken))
	secretKey := secretMAC.Sum(nil)

	// expected_hash = HMAC_SHA256(secret_key, data_check_string)
	dataMAC := hmac.New(sha256.New, secretKey)
	dataMAC.Write([]byte(b.String()))
	expectedHash := dataMAC.Sum(nil)

	if !hmac.Equal(providedHash, expectedHash) {
		return User{}, fmt.Errorf("%w: signature mismatch", ErrInvalidInitData)
	}

	authDateRaw := values.Get("auth_date")
	authDateSec, err := strconv.ParseInt(authDateRaw, 10, 64)
	if err != nil || authDateSec <= 0 {
		return User{}, fmt.Errorf("%w: invalid auth_date", ErrInvalidInitData)
	}
	now := v.now()
	authTime := time.Unix(authDateSec, 0)
	if now.Sub(authTime) > v.maxAge || authTime.Sub(now) > time.Minute {
		return User{}, ErrExpiredInitData
	}

	userRaw := values.Get("user")
	if userRaw == "" {
		return User{}, fmt.Errorf("%w: missing user", ErrInvalidInitData)
	}
	var user User
	if err := json.Unmarshal([]byte(userRaw), &user); err != nil {
		return User{}, fmt.Errorf("%w: invalid user json", ErrInvalidInitData)
	}
	if user.ID != v.adminID {
		return User{}, ErrForbiddenUser
	}

	return user, nil
}

// Middleware protects HTTP and WebSocket endpoints using Telegram initData.
// Supported locations:
//   - X-Telegram-Init-Data header
//   - Authorization: tma <initData>
//   - ?initData=<initData> query parameter (for browser WebSocket upgrades)
func (v *Verifier) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := extractInitData(r)
		user, err := v.Verify(raw)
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

func extractInitData(r *http.Request) string {
	if h := strings.TrimSpace(r.Header.Get("X-Telegram-Init-Data")); h != "" {
		return h
	}
	if authHeader := strings.TrimSpace(r.Header.Get("Authorization")); authHeader != "" {
		if strings.HasPrefix(strings.ToLower(authHeader), "tma ") {
			return strings.TrimSpace(authHeader[4:])
		}
	}
	return strings.TrimSpace(r.URL.Query().Get("initData"))
}
