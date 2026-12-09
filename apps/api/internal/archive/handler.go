package archive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// maxArchiveBytes — предел тела запроса импорта. Экспортированный архив
// дерева первого релиза заметно меньше; лимит защищает API от гигантских
// файлов и совпадает с границей из спеки EP-006 (50 МБ).
const maxArchiveBytes = 50 << 20

// ServiceAPI — операции сервиса архивов, нужные HTTP-слою. Интерфейс
// позволяет подменять сервис в тестах обработчика.
type ServiceAPI interface {
	Export(ctx context.Context, userID, treeID uuid.UUID) (Archive, error)
	Import(ctx context.Context, userID uuid.UUID, a Archive) (trees.Tree, ImportStats, error)
}

// Handler — HTTP-обработчики экспорта и импорта дерева.
type Handler struct {
	Service ServiceAPI
	Logger  *slog.Logger
}

// NewHandler создаёт обработчик поверх сервиса архивов.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// Register вешает маршруты архивов на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
// Пользователь берётся из authz.WithUserID, установленного middleware сессии.
//
//	GET  {prefix}/trees/{treeId}/export — скачать архив дерева;
//	POST {prefix}/trees/import         — импортировать архив новым деревом.
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("GET "+base+"/trees/{treeId}/export", h.Export)
	mux.HandleFunc("POST "+base+"/trees/import", h.Import)
}

// treeJSON — представление созданного дерева в ответе импорта.
type treeJSON struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	OwnerUserID uuid.UUID `json:"ownerUserId"`
	Visibility  string    `json:"visibility"`
}

// importResponse — ответ POST /trees/import: новое дерево и статистика
// перенесённых сущностей.
type importResponse struct {
	Tree     treeJSON    `json:"tree"`
	Imported ImportStats `json:"imported"`
}

// Export обрабатывает GET /trees/{treeId}/export и отдаёт архив вложением.
func (h *Handler) Export(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	if h.Service == nil {
		h.logInternal(r, "сервис архивов не подключён", errors.New("archive: service == nil"))
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
		return
	}

	a, err := h.Service.Export(r.Context(), userID, treeID)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}

	// Сначала кодируем целиком: при ошибке кодирования клиент получает 500, а
	// не половину файла с уже отправленным заголовком 200.
	body, err := json.Marshal(a)
	if err != nil {
		h.logInternal(r, "закодировать архив", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"linorian-tree-%s.json\"", treeID))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// Import обрабатывает POST /trees/import: читает архив из тела, создаёт новое
// дерево текущего пользователя и возвращает его вместе со статистикой.
func (h *Handler) Import(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	if h.Service == nil {
		h.logInternal(r, "сервис архивов не подключён", errors.New("archive: service == nil"))
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
		return
	}

	archive, ok := decodeArchive(w, r)
	if !ok {
		return
	}

	tree, stats, err := h.Service.Import(r.Context(), userID, archive)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, importResponse{
		Tree: treeJSON{
			ID:          tree.ID,
			Name:        tree.Name,
			OwnerUserID: tree.OwnerUserID,
			Visibility:  tree.Visibility,
		},
		Imported: stats,
	})
}

// decodeArchive читает ровно один JSON-архив из тела запроса в пределах
// лимита. Ответ на ошибку уже отправлен, поэтому второй результат false
// означает «обработчик должен завершиться».
func decodeArchive(w http.ResponseWriter, r *http.Request) (Archive, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxArchiveBytes)
	dec := json.NewDecoder(r.Body)
	var a Archive
	if err := dec.Decode(&a); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteError(w, http.StatusBadRequest, "validation_error",
				fmt.Sprintf("архив больше %d МБ", maxArchiveBytes>>20))
			return Archive{}, false
		}
		httpx.WriteError(w, http.StatusBadRequest, "validation_error",
			"тело запроса должно быть JSON-архивом дерева")
		return Archive{}, false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "в теле запроса лишние данные")
		return Archive{}, false
	}
	return a, true
}

// authUser достаёт пользователя из контекста или отвечает 401.
func authUser(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	userID, ok := authz.UserIDFrom(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "требуется аутентификация")
		return uuid.Nil, false
	}
	return userID, true
}

// pathUUID разбирает UUID из переменной пути или отвечает 400.
func pathUUID(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	raw := strings.TrimSpace(r.PathValue(name))
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "некорректный идентификатор в пути")
		return uuid.Nil, false
	}
	return id, true
}

// writeServiceError переводит доменные ошибки в единый формат ошибок API.
// Подробность валидации отдаётся клиенту: он исправляет собственный архив, а
// чужих данных в сообщении нет. Остальные ошибки не раскрывают внутренностей.
func (h *Handler) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrValidation):
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", validationMessage(err))
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "дерево не найдено")
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "недостаточно прав")
	case errors.Is(err, ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "conflict", "архив конфликтует с данными хранилища")
	case errors.Is(err, trees.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "дерево не найдено")
	case errors.Is(err, trees.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "недостаточно прав")
	case errors.Is(err, trees.ErrValidation):
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "некорректные параметры запроса")
	default:
		h.logInternal(r, "экспорт или импорт архива", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
	}
}

// validationMessage убирает технический префикс пакета из сообщения об ошибке.
func validationMessage(err error) string {
	message := err.Error()
	prefix := ErrValidation.Error() + ": "
	if strings.HasPrefix(message, prefix) {
		return strings.TrimPrefix(message, prefix)
	}
	return message
}

// logInternal пишет сбой в лог с request ID, не раскрывая детали клиенту.
func (h *Handler) logInternal(r *http.Request, what string, err error) {
	logger := h.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Error("archive: "+what,
		"error", err,
		"method", r.Method,
		"path", r.URL.Path,
		"request_id", httpx.RequestIDFromContext(r.Context()),
	)
}
