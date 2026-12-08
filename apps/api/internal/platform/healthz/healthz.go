// Package healthz отдаёт GET /healthz: живость процесса и доступность БД.
//
// Ответ 200 — сервис готов обслуживать запросы. Ответ 503 — процесс жив, но
// зависимость недоступна; наружу отдаётся только класс причины, подробности
// уходят в лог, чтобы не раскрывать адреса и учётные записи инфраструктуры.
package healthz

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
)

// DefaultTimeout ограничивает проверку зависимости: healthz должен отвечать
// быстро даже при зависшей базе.
const DefaultTimeout = 2 * time.Second

// Pinger — минимальный контракт зависимости, которую проверяет healthz.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Handler отвечает на GET /healthz.
type Handler struct {
	Version string
	DB      Pinger
	Timeout time.Duration
	Log     *slog.Logger
}

// New создаёт обработчик проверки здоровья.
func New(version string, db Pinger) *Handler {
	return &Handler{Version: version, DB: db, Timeout: DefaultTimeout}
}

type response struct {
	Status  string `json:"status"`
	Version string `json:"version"`
	Reason  string `json:"reason,omitempty"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	if h.DB == nil {
		httpx.WriteJSON(w, http.StatusOK, response{Status: "ok", Version: h.Version})
		return
	}

	timeout := h.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	if err := h.DB.Ping(ctx); err != nil {
		if h.Log != nil {
			h.Log.Error("healthz: база недоступна", "error", err)
		}
		httpx.WriteJSON(w, http.StatusServiceUnavailable, response{
			Status:  "unavailable",
			Version: h.Version,
			Reason:  "database",
		})
		return
	}

	httpx.WriteJSON(w, http.StatusOK, response{Status: "ok", Version: h.Version})
}
