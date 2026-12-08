package identity

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

// Коды ошибок API. Строки стабильны: по ним клиент различает ситуации, поэтому
// меняются только вместе с OpenAPI.
const (
	codeBadRequest         = "bad_request"
	codeRequestTooLarge    = "request_too_large"
	codeValidationFailed   = "validation_failed"
	codeEmailTaken         = "email_taken"
	codeInvalidCredentials = "invalid_credentials"
	codeUnauthorized       = "unauthorized"
	codeInternal           = "internal_error"
)

// maxRequestBodyBytes ограничивает тело запроса аутентификации. Больше полей,
// чем email, пароль и имя, здесь не бывает.
const maxRequestBodyBytes = 64 << 10

// AuthService — то, что обработчикам нужно от сервиса учётных записей. Интерфейс
// позволяет тестировать HTTP-слой без базы; в бою сюда передаётся *Service.
type AuthService interface {
	Register(ctx context.Context, email, password, displayName string) (User, error)
	Authenticate(ctx context.Context, email, password string) (User, error)
	CreateSession(ctx context.Context, userID uuid.UUID) (token string, expires time.Time, err error)
	UserByToken(ctx context.Context, token string) (User, error)
	RevokeSession(ctx context.Context, token string) error
}

// Handler — HTTP-обработчики входа и текущего пользователя. Маршруты вешает
// вызывающий код (internal/api):
//
//	POST /api/v1/auth/register → h.Register
//	POST /api/v1/auth/login    → h.Login
//	POST /api/v1/auth/logout   → h.Logout
//	GET  /api/v1/users/me      → h.Me
type Handler struct {
	svc    AuthService
	secure bool
}

// NewHandler собирает обработчики поверх сервиса. secure включает флаг Secure у
// cookie сессии: true при APP_ENV=prod, false в dev и test, где API отвечает по
// http. Пакет окружение не читает — решение принимает main.
func NewHandler(svc AuthService, secure bool) *Handler {
	return &Handler{svc: svc, secure: secure}
}

// registerRequest — тело POST /auth/register.
type registerRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
}

// loginRequest — тело POST /auth/login.
type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// userResponse — учётная запись в ответах API. Поля в camelCase, как в OpenAPI;
// хэш пароля и служебные колонки не отдаются.
type userResponse struct {
	ID              uuid.UUID `json:"id"`
	Email           string    `json:"email"`
	DisplayName     string    `json:"displayName"`
	IsPlatformAdmin bool      `json:"isPlatformAdmin"`
	CreatedAt       time.Time `json:"createdAt"`
}

func newUserResponse(user User) userResponse {
	return userResponse{
		ID:              user.ID,
		Email:           user.Email,
		DisplayName:     user.DisplayName,
		IsPlatformAdmin: user.IsPlatformAdmin,
		CreatedAt:       user.CreatedAt,
	}
}

// Register — POST /api/v1/auth/register: создаёт учётную запись и отвечает 201 с
// её данными. Сессию регистрация не открывает: клиент входит через /auth/login.
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	noStore(w)

	var req registerRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	user, err := h.svc.Register(r.Context(), req.Email, req.Password, req.DisplayName)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, newUserResponse(user))
}

// Login — POST /api/v1/auth/login: проверяет email и пароль, открывает сессию и
// ставит cookie. Неверная пара даёт 401 без подсказки, что именно неверно.
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	noStore(w)

	var req loginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	user, err := h.svc.Authenticate(r.Context(), req.Email, req.Password)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}

	token, expires, err := h.svc.CreateSession(r.Context(), user.ID)
	if err != nil {
		h.logError(r, "identity: открыть сессию", err)
		httpx.WriteError(w, http.StatusInternalServerError, codeInternal, "внутренняя ошибка сервера")
		return
	}

	h.SetSessionCookie(w, token, expires)
	httpx.WriteJSON(w, http.StatusOK, newUserResponse(user))
}

// Logout — POST /api/v1/auth/logout: отзывает сессию, если она есть, и в любом
// случае удаляет cookie. Отвечает 204: клиенту нечего делать с подробностями, а
// повторный выход не должен быть ошибкой.
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	noStore(w)

	if token := SessionTokenFromRequest(r); token != "" {
		if err := h.svc.RevokeSession(r.Context(), token); err != nil && !errors.Is(err, ErrUnauthorized) {
			// Cookie всё равно удаляем: иначе пользователь останется с
			// недействительной сессией и не сможет выйти из неё.
			h.logError(r, "identity: отозвать сессию", err)
		}
	}

	h.ClearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// Me — GET /api/v1/users/me: возвращает владельца сессии. Без cookie, с чужим,
// истёкшим или отозванным токеном — 401 unauthorized.
func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	noStore(w)

	token := SessionTokenFromRequest(r)
	if token == "" {
		httpx.WriteError(w, http.StatusUnauthorized, codeUnauthorized, "требуется вход")
		return
	}

	user, err := h.svc.UserByToken(r.Context(), token)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, newUserResponse(user))
}

// SetSessionCookie ставит cookie сессии с учётом флага Secure обработчика.
func (h *Handler) SetSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	SetSessionCookie(w, token, expires, h.secure)
}

// ClearSessionCookie удаляет cookie сессии с учётом флага Secure обработчика.
func (h *Handler) ClearSessionCookie(w http.ResponseWriter) {
	ClearSessionCookie(w, h.secure)
}

// writeServiceError переводит ошибку сервиса в ответ API. Незнакомые ошибки
// логируются и превращаются в 500 без текста: наружу не уходят ни SQL, ни
// адреса базы.
func (h *Handler) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	var validation *ValidationError
	switch {
	case errors.As(err, &validation):
		httpx.WriteError(w, http.StatusBadRequest, codeValidationFailed, validation.Message)
	case errors.Is(err, ErrValidation):
		httpx.WriteError(w, http.StatusBadRequest, codeValidationFailed, "данные не прошли проверку")
	case errors.Is(err, ErrEmailTaken):
		httpx.WriteError(w, http.StatusConflict, codeEmailTaken, "email уже зарегистрирован")
	case errors.Is(err, ErrInvalidCredentials):
		httpx.WriteError(w, http.StatusUnauthorized, codeInvalidCredentials, "неверный email или пароль")
	case errors.Is(err, ErrUnauthorized):
		httpx.WriteError(w, http.StatusUnauthorized, codeUnauthorized, "требуется вход")
	default:
		h.logError(r, "identity: запрос не выполнен", err)
		httpx.WriteError(w, http.StatusInternalServerError, codeInternal, "внутренняя ошибка сервера")
	}
}

// logError пишет внутреннюю ошибку в лог с идентификатором запроса. Текст
// ошибки остаётся в логах и не попадает в ответ.
func (h *Handler) logError(r *http.Request, message string, err error) {
	slog.Default().Error(message,
		"error", err,
		"method", r.Method,
		"path", r.URL.Path,
		"request_id", httpx.RequestIDFromContext(r.Context()),
	)
}

// noStore запрещает кэшировать ответы аутентификации: cookie и данные учётной
// записи не должны оседать в прокси и браузерном кэше.
func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

// decodeJSON читает JSON-тело запроса. Ошибка возвращается как есть: её
// разбирает writeDecodeError.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	return json.NewDecoder(r.Body).Decode(dst)
}

// writeDecodeError отвечает на нечитаемое тело: слишком большое — 413, любое
// другое — 400.
func writeDecodeError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, codeRequestTooLarge, "тело запроса слишком велико")
		return
	}
	httpx.WriteError(w, http.StatusBadRequest, codeBadRequest, "тело запроса должно быть JSON-объектом")
}
