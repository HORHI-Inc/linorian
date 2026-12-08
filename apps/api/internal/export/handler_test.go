package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/treeview"
	"github.com/google/uuid"
)

// fakeService подменяет доменный слой в тестах HTTP и запоминает аргументы.
type fakeService struct {
	buildFn func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, int) (Scene, error)

	called   bool
	userID   uuid.UUID
	treeID   uuid.UUID
	centerID uuid.UUID
	up       int
	down     int
}

func (f *fakeService) Build(ctx context.Context, userID, treeID, centerID uuid.UUID, up, down int) (Scene, error) {
	f.called = true
	f.userID = userID
	f.treeID = treeID
	f.centerID = centerID
	f.up = up
	f.down = down
	if f.buildFn == nil {
		return Scene{}, nil
	}
	return f.buildFn(ctx, userID, treeID, centerID, up, down)
}

// newTestMux собирает mux с маршрутами экспорта.
func newTestMux(service ServiceAPI) *http.ServeMux {
	mux := http.NewServeMux()
	NewHandler(service).Register(mux, "/api/v1")
	return mux
}

// doRequest выполняет запрос через mux; user == nil означает анонимный запрос.
func doRequest(mux *http.ServeMux, method, target string, user *uuid.UUID) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if user != nil {
		req = req.WithContext(authz.WithUserID(req.Context(), *user))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// decodeError разбирает единый формат ошибки API.
func decodeError(t *testing.T, rec *httptest.ResponseRecorder) httpx.ErrorResponse {
	t.Helper()
	var body httpx.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("разобрать ошибку %q: %v", rec.Body.String(), err)
	}
	return body
}

// errorFromService — фейк сервиса, всегда возвращающий ошибку.
func errorFromService(err error) *fakeService {
	return &fakeService{buildFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, int) (Scene, error) {
		return Scene{}, err
	}}
}

// TestExportSVGHandler проверяет параметры запроса, заголовки и тело SVG.
func TestExportSVGHandler(t *testing.T) {
	service := &fakeService{buildFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, int) (Scene, error) {
		return sampleScene(), nil
	}}
	rec := doRequest(newTestMux(service), http.MethodGet,
		"/api/v1/trees/"+testTree.String()+"/export.svg?centerPersonId="+testCenter.String()+"&ancestorDepth=1&descendantDepth=3",
		&testUser)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200; тело %s", rec.Code, rec.Body.String())
	}
	if !service.called {
		t.Fatal("сервис не вызван")
	}
	if service.userID != testUser || service.treeID != testTree || service.centerID != testCenter {
		t.Fatalf("сервис получил пользователя %v, дерево %v, центр %v",
			service.userID, service.treeID, service.centerID)
	}
	if service.up != 1 || service.down != 3 {
		t.Fatalf("глубины = %d/%d, хотим 1/3", service.up, service.down)
	}

	if got := rec.Header().Get("Content-Type"); got != "image/svg+xml" {
		t.Fatalf("Content-Type = %q", got)
	}
	wantDisposition := `attachment; filename="linorian-tree-` + testTree.String() + `.svg"`
	if got := rec.Header().Get("Content-Disposition"); got != wantDisposition {
		t.Fatalf("Content-Disposition = %q, хотим %q", got, wantDisposition)
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(rec.Body.Len()) {
		t.Fatalf("Content-Length = %q, тело %d байт", got, rec.Body.Len())
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte(`<?xml version="1.0"`)) {
		t.Fatalf("тело не SVG: %q", rec.Body.String()[:min(40, rec.Body.Len())])
	}
	if !strings.Contains(rec.Body.String(), "Иван Романов") {
		t.Fatal("в SVG нет имени из сцены")
	}
}

// TestExportPDFHandler проверяет параметры запроса, заголовки и тело PDF.
func TestExportPDFHandler(t *testing.T) {
	service := &fakeService{buildFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, int) (Scene, error) {
		return sampleScene(), nil
	}}
	rec := doRequest(newTestMux(service), http.MethodGet,
		"/api/v1/trees/"+testTree.String()+"/export.pdf?centerPersonId="+testCenter.String(),
		&testUser)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200; тело %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/pdf" {
		t.Fatalf("Content-Type = %q", got)
	}
	wantDisposition := `attachment; filename="linorian-tree-` + testTree.String() + `.pdf"`
	if got := rec.Header().Get("Content-Disposition"); got != wantDisposition {
		t.Fatalf("Content-Disposition = %q, хотим %q", got, wantDisposition)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF")) {
		t.Fatalf("тело не PDF: %q", rec.Body.Bytes()[:min(20, rec.Body.Len())])
	}
	if rec.Body.Len() < 1000 {
		t.Fatalf("PDF слишком короткий: %d байт", rec.Body.Len())
	}
}

// TestExportDefaults проверяет глубины по умолчанию и пустую сцену сервиса.
func TestExportDefaults(t *testing.T) {
	service := &fakeService{buildFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, int) (Scene, error) {
		return EmptyScene(), nil
	}}
	rec := doRequest(newTestMux(service), http.MethodGet,
		"/api/v1/trees/"+testTree.String()+"/export.pdf?centerPersonId="+testCenter.String(), &testUser)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200; тело %s", rec.Code, rec.Body.String())
	}
	if service.up != treeview.DefaultDepth || service.down != treeview.DefaultDepth {
		t.Fatalf("глубины = %d/%d, хотим %d/%d",
			service.up, service.down, treeview.DefaultDepth, treeview.DefaultDepth)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF")) {
		t.Fatal("пустая сцена дала не PDF")
	}
}

// TestExportZeroDepth проверяет, что глубина 0 передаётся как есть.
func TestExportZeroDepth(t *testing.T) {
	service := &fakeService{}
	rec := doRequest(newTestMux(service), http.MethodGet,
		"/api/v1/trees/"+testTree.String()+"/export.svg?centerPersonId="+testCenter.String()+"&ancestorDepth=0&descendantDepth=0",
		&testUser)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200; тело %s", rec.Code, rec.Body.String())
	}
	if service.up != 0 || service.down != 0 {
		t.Fatalf("глубины = %d/%d, хотим 0/0", service.up, service.down)
	}
}

// TestExportBadParameters проверяет 400/401 до вызова сервиса.
func TestExportBadParameters(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		target     string
		user       *uuid.UUID
		wantStatus int
		wantCode   string
	}{
		{
			name:       "нет пользователя",
			target:     "/api/v1/trees/" + testTree.String() + "/export.svg?centerPersonId=" + testCenter.String(),
			wantStatus: http.StatusUnauthorized,
			wantCode:   "unauthorized",
		},
		{
			name:       "некорректное дерево",
			target:     "/api/v1/trees/не-uuid/export.svg?centerPersonId=" + testCenter.String(),
			user:       &testUser,
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
		},
		{
			name:       "нулевое дерево",
			target:     "/api/v1/trees/00000000-0000-0000-0000-000000000000/export.svg?centerPersonId=" + testCenter.String(),
			user:       &testUser,
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
		},
		{
			name:       "без центра",
			target:     "/api/v1/trees/" + testTree.String() + "/export.svg",
			user:       &testUser,
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
		},
		{
			name:       "пустой центр",
			target:     "/api/v1/trees/" + testTree.String() + "/export.svg?centerPersonId=",
			user:       &testUser,
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
		},
		{
			name:       "некорректный центр",
			target:     "/api/v1/trees/" + testTree.String() + "/export.svg?centerPersonId=не-uuid",
			user:       &testUser,
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
		},
		{
			name:       "нулевой центр",
			target:     "/api/v1/trees/" + testTree.String() + "/export.svg?centerPersonId=00000000-0000-0000-0000-000000000000",
			user:       &testUser,
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
		},
		{
			name:       "отрицательная глубина",
			target:     "/api/v1/trees/" + testTree.String() + "/export.svg?centerPersonId=" + testCenter.String() + "&ancestorDepth=-1",
			user:       &testUser,
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
		},
		{
			name:       "нечисловая глубина",
			target:     "/api/v1/trees/" + testTree.String() + "/export.pdf?centerPersonId=" + testCenter.String() + "&descendantDepth=два",
			user:       &testUser,
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeService{}
			method := tt.method
			if method == "" {
				method = http.MethodGet
			}
			rec := doRequest(newTestMux(service), method, tt.target, tt.user)
			if rec.Code != tt.wantStatus {
				t.Fatalf("статус = %d, хотим %d; тело %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if body := decodeError(t, rec); body.Error.Code != tt.wantCode {
				t.Fatalf("код ошибки = %q, хотим %q", body.Error.Code, tt.wantCode)
			}
			if service.called {
				t.Fatal("сервис не должен вызываться при некорректных параметрах")
			}
		})
	}
}

// TestExportErrors проверяет перевод доменных ошибок в коды API.
func TestExportErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"валидация", ErrValidation, http.StatusBadRequest, "validation_error"},
		{"запрещено", ErrForbidden, http.StatusForbidden, "forbidden"},
		{"не найдено", ErrNotFound, http.StatusNotFound, "not_found"},
		{"внутренняя", errors.New("boom"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(newTestMux(errorFromService(tt.err)), http.MethodGet,
				"/api/v1/trees/"+testTree.String()+"/export.pdf?centerPersonId="+testCenter.String(), &testUser)
			if rec.Code != tt.wantStatus {
				t.Fatalf("статус = %d, хотим %d; тело %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if body := decodeError(t, rec); body.Error.Code != tt.wantCode {
				t.Fatalf("код ошибки = %q, хотим %q", body.Error.Code, tt.wantCode)
			}
		})
	}
}

// TestExportServiceMissing проверяет 500, если сервис не подключён.
func TestExportServiceMissing(t *testing.T) {
	rec := doRequest(newTestMux(nil), http.MethodGet,
		"/api/v1/trees/"+testTree.String()+"/export.svg?centerPersonId="+testCenter.String(), &testUser)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("статус = %d, хотим 500", rec.Code)
	}
	if body := decodeError(t, rec); body.Error.Code != "internal_error" {
		t.Fatalf("код ошибки = %q, хотим internal_error", body.Error.Code)
	}
}

// TestExportRegisterRoutes проверяет маршруты: неизвестный путь не
// перехватывается, чужой метод получает 405.
func TestExportRegisterRoutes(t *testing.T) {
	mux := newTestMux(&fakeService{})
	rec := doRequest(mux, http.MethodGet, "/api/v1/trees/"+testTree.String()+"/unknown", &testUser)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("неизвестный путь: статус = %d, хотим 404", rec.Code)
	}
	rec = doRequest(mux, http.MethodPost,
		"/api/v1/trees/"+testTree.String()+"/export.svg?centerPersonId="+testCenter.String(), &testUser)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: статус = %d, хотим 405", rec.Code)
	}
}
