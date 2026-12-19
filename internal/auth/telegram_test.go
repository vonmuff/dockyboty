package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func signInitData(botToken string, params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var check strings.Builder
	q := url.Values{}
	for i, k := range keys {
		if i > 0 {
			check.WriteByte('\n')
		}
		check.WriteString(k)
		check.WriteByte('=')
		check.WriteString(params[k])
		q.Set(k, params[k])
	}

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(botToken))
	dataMAC := hmac.New(sha256.New, secretMAC.Sum(nil))
	dataMAC.Write([]byte(check.String()))
	q.Set("hash", hex.EncodeToString(dataMAC.Sum(nil)))

	return q.Encode()
}

func TestVerifier_ValidInitData(t *testing.T) {
	const token = "123456:TEST_TOKEN"
	const adminID = int64(999001)
	fixedNow := time.Unix(1700000100, 0)

	v := NewVerifier(token, adminID, time.Hour, false)
	v.now = func() time.Time { return fixedNow }

	raw := signInitData(token, map[string]string{
		"auth_date": strconv.FormatInt(fixedNow.Add(-5*time.Minute).Unix(), 10),
		"query_id":  "AAHdF6IQAAAAAN0XohDhrOrc",
		"user":      `{"id":999001,"first_name":"Maxim","username":"muff"}`,
	})

	user, err := v.Verify(raw)
	if err != nil {
		t.Fatalf("expected valid initData, got error: %v", err)
	}
	if user.ID != adminID || user.Username != "muff" {
		t.Fatalf("unexpected user: %+v", user)
	}
}

func TestVerifier_RejectsTamperedSignature(t *testing.T) {
	const token = "123456:TEST_TOKEN"
	fixedNow := time.Unix(1700000100, 0)

	v := NewVerifier(token, 999001, time.Hour, false)
	v.now = func() time.Time { return fixedNow }

	raw := signInitData("wrong:token", map[string]string{
		"auth_date": strconv.FormatInt(fixedNow.Unix(), 10),
		"user":      `{"id":999001,"first_name":"Maxim"}`,
	})

	if _, err := v.Verify(raw); !errors.Is(err, ErrInvalidInitData) {
		t.Fatalf("expected ErrInvalidInitData, got %v", err)
	}
}

func TestVerifier_RejectsNonAdminUser(t *testing.T) {
	const token = "123456:TEST_TOKEN"
	fixedNow := time.Unix(1700000100, 0)

	v := NewVerifier(token, 999001, time.Hour, false)
	v.now = func() time.Time { return fixedNow }

	raw := signInitData(token, map[string]string{
		"auth_date": strconv.FormatInt(fixedNow.Unix(), 10),
		"user":      `{"id":12345,"first_name":"Stranger"}`,
	})

	if _, err := v.Verify(raw); !errors.Is(err, ErrForbiddenUser) {
		t.Fatalf("expected ErrForbiddenUser, got %v", err)
	}
}

func TestVerifier_RejectsExpiredInitData(t *testing.T) {
	const token = "123456:TEST_TOKEN"
	fixedNow := time.Unix(1700000100, 0)

	v := NewVerifier(token, 999001, time.Hour, false)
	v.now = func() time.Time { return fixedNow }

	raw := signInitData(token, map[string]string{
		"auth_date": strconv.FormatInt(fixedNow.Add(-2*time.Hour).Unix(), 10),
		"user":      `{"id":999001,"first_name":"Maxim"}`,
	})

	if _, err := v.Verify(raw); !errors.Is(err, ErrExpiredInitData) {
		t.Fatalf("expected ErrExpiredInitData, got %v", err)
	}
}

func TestVerifier_MiddlewareHeaderAndDevBypass(t *testing.T) {
	const token = "123456:TEST_TOKEN"
	fixedNow := time.Unix(1700000100, 0)

	v := NewVerifier(token, 999001, time.Hour, false)
	v.now = func() time.Time { return fixedNow }

	handler := v.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFromContext(r.Context())
		if !ok || u.ID != 999001 {
			t.Fatalf("missing user in context")
		}
		w.WriteHeader(http.StatusOK)
	}))

	// Missing header -> 401
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/me", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Valid header -> 200
	raw := signInitData(token, map[string]string{
		"auth_date": strconv.FormatInt(fixedNow.Unix(), 10),
		"user":      `{"id":999001,"first_name":"Maxim"}`,
	})
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Header.Set("X-Telegram-Init-Data", raw)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	// Dev bypass -> 200 without header
	dev := NewVerifier("", 0, time.Hour, true)
	devRec := httptest.NewRecorder()
	dev.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(devRec, httptest.NewRequest(http.MethodGet, "/api/me", nil))
	if devRec.Code != http.StatusOK {
		t.Fatalf("expected 200 in dev bypass, got %d", devRec.Code)
	}
}

func TestVerifier_WSTicketSingleUseAndExpiry(t *testing.T) {
	now := time.Unix(1700000100, 0)
	v := NewVerifier("tok", 999001, time.Hour, false)
	v.now = func() time.Time { return now }
	v.ticketTTL = 10 * time.Second

	ticket, err := v.IssueWSTicket(User{ID: 999001, FirstName: "Maxim"})
	if err != nil || ticket == "" {
		t.Fatalf("IssueWSTicket failed: %v", err)
	}

	// First consume via WSMiddleware succeeds.
	handler := v.WSMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFromContext(r.Context())
		if !ok || u.ID != 999001 {
			t.Fatalf("missing user in ws context")
		}
		w.WriteHeader(http.StatusOK)
	}))

	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/ws/metrics?ticket="+ticket, nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 on first ticket use, got %d", rec1.Code)
	}

	// Second consume of the same ticket must fail (single-use).
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/ws/metrics?ticket="+ticket, nil))
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed ticket, got %d", rec2.Code)
	}

	// Expired ticket must fail.
	expiredTicket, err := v.IssueWSTicket(User{ID: 999001})
	if err != nil {
		t.Fatalf("IssueWSTicket failed: %v", err)
	}
	now = now.Add(11 * time.Second)
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/ws/metrics?ticket="+expiredTicket, nil))
	if rec3.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on expired ticket, got %d", rec3.Code)
	}
}
