package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/oneaccord/restro/api/internal/config"
	"github.com/oneaccord/restro/api/internal/realtime"
	"github.com/oneaccord/restro/api/internal/server"
)

// The four signup services are mounted under /api: AccountService answers
// (signup is off in a zero Config → failed_precondition, HTTP 400); the other
// skeletons answer unimplemented (HTTP 501), not 404.
func TestSignupServicesMounted(t *testing.T) {
	h := server.New(server.Deps{Cfg: &config.Config{Env: "dev"}, Log: zap.NewNop(), Hub: realtime.NewHub()})
	req := httptest.NewRequest(http.MethodPost, "/api/restaurant.v1.AccountService/Signup", strings.NewReader(
		`{"name":"Ram","restaurantName":"Momo House","email":"ram@example.com",`+
			`"mobile":"9800000000","password":"secret123","language":"LANGUAGE_EN"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "failed_precondition") {
		t.Fatalf("Signup: status = %d, want 400 failed_precondition (%s)", rec.Code, rec.Body.String())
	}
	for path, body := range map[string]string{
		"/api/restaurant.v1.SubscriptionService/GetSubscription": `{}`,
		"/api/restaurant.v1.ConsoleService/ListRestaurants":      `{}`,
	} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "unimplemented") {
			t.Fatalf("%s: status = %d, want 501 unimplemented (%s)", path, rec.Code, rec.Body.String())
		}
	}
}

// SetupService is implemented: a logged-out call is mounted and answers
// unauthenticated (401), not 404 or 501.
func TestSetupServiceMounted(t *testing.T) {
	h := server.New(server.Deps{Cfg: &config.Config{Env: "dev"}, Log: zap.NewNop(), Hub: realtime.NewHub()})
	req := httptest.NewRequest(http.MethodPost, "/api/restaurant.v1.SetupService/GetChecklist", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (%s)", rec.Code, rec.Body.String())
	}
}

// The dev-only last-code route exists in dev and not in prod.
func TestDevLastCodeRouteOnlyInDev(t *testing.T) {
	for env, want := range map[string]int{"dev": http.StatusOK, "prod": http.StatusNotFound} {
		h := server.New(server.Deps{Cfg: &config.Config{Env: env}, Log: zap.NewNop(), Hub: realtime.NewHub()})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/dev/last-code?email=nobody@example.com", nil))
		if rec.Code != want {
			t.Fatalf("%s: status = %d, want %d", env, rec.Code, want)
		}
	}
}
