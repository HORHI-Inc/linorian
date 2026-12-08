package healthz_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/healthz"
)

type pingFunc func(ctx context.Context) error

func (f pingFunc) Ping(ctx context.Context) error { return f(ctx) }

type healthBody struct {
	Status  string `json:"status"`
	Version string `json:"version"`
	Reason  string `json:"reason"`
}

func request(t *testing.T, handler http.Handler, method string) (*httptest.ResponseRecorder, healthBody) {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(method, "/healthz", nil))

	var body healthBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v; тело: %q", err, rec.Body.String())
	}
	return rec, body
}

func TestHealthzOK(t *testing.T) {
	handler := healthz.New("1.2.3", pingFunc(func(context.Context) error { return nil }))

	rec, body := request(t, handler, http.MethodGet)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusOK)
	}
	if body.Status != "ok" {
		t.Errorf("status: получили %q, хотим %q", body.Status, "ok")
	}
	if body.Version != "1.2.3" {
		t.Errorf("version: получили %q, хотим %q", body.Version, "1.2.3")
	}
	if body.Reason != "" {
		t.Errorf("reason у здорового сервиса должен быть пустым, получили %q", body.Reason)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type: получили %q, хотим application/json", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control: получили %q, хотим no-store", cc)
	}
}

func TestHealthzDatabaseUnavailable(t *testing.T) {
	handler := healthz.New("1.2.3", pingFunc(func(context.Context) error {
		return errors.New("dial tcp 127.0.0.1:5999: connect: connection refused")
	}))

	rec, body := request(t, handler, http.MethodGet)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusServiceUnavailable)
	}
	if body.Status != "unavailable" {
		t.Errorf("status: получили %q, хотим %q", body.Status, "unavailable")
	}
	if body.Reason != "database" {
		t.Errorf("reason: получили %q, хотим %q", body.Reason, "database")
	}
	if body.Version != "1.2.3" {
		t.Errorf("version: получили %q, хотим %q", body.Version, "1.2.3")
	}
	// Наружу не должны уходить адреса, порты и учётные записи инфраструктуры.
	raw := rec.Body.String()
	for _, leak := range []string{"127.0.0.1", "5999", "connection refused"} {
		if strings.Contains(raw, leak) {
			t.Errorf("ответ раскрывает внутреннюю деталь %q: %s", leak, raw)
		}
	}
}

func TestHealthzPingTimeout(t *testing.T) {
	handler := healthz.New("", pingFunc(func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}))
	handler.Timeout = 20 * time.Millisecond

	start := time.Now()
	rec, body := request(t, handler, http.MethodGet)
	elapsed := time.Since(start)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusServiceUnavailable)
	}
	if body.Reason != "database" {
		t.Errorf("reason: получили %q, хотим %q", body.Reason, "database")
	}
	if elapsed > time.Second {
		t.Errorf("healthz не уложился в таймаут: %s", elapsed)
	}
}

func TestHealthzMethodNotAllowed(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", healthz.New("", nil))

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/healthz", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusMethodNotAllowed)
	}
}
