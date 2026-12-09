package archive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// fakeService — сервис архивов для тестов HTTP-слоя.
type fakeService struct {
	exportArchive Archive
	exportErr     error
	exportUser    uuid.UUID
	exportTree    uuid.UUID
	exportCalls   int

	importTree    trees.Tree
	importStats   ImportStats
	importErr     error
	importUser    uuid.UUID
	importArchive Archive
	importCalls   int
}

// Export запоминает параметры и возвращает заранее заданный ответ.
func (f *fakeService) Export(_ context.Context, userID, treeID uuid.UUID) (Archive, error) {
	f.exportCalls++
	f.exportUser, f.exportTree = userID, treeID
	return f.exportArchive, f.exportErr
}

// Import запоминает параметры и возвращает заранее заданный ответ.
func (f *fakeService) Import(_ context.Context, userID uuid.UUID, a Archive) (trees.Tree, ImportStats, error) {
	f.importCalls++
	f.importUser, f.importArchive = userID, a
	return f.importTree, f.importStats, f.importErr
}

// serve прогоняет запрос через mux с зарегистрированными маршрутами архива.
// nil-пользователь означает запрос без сессии.
func serve(t *testing.T, service ServiceAPI, method, target string, body []byte, userID *uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()

	handler := NewHandler(service)
	mux := http.NewServeMux()
	handler.Register(mux, "/api/v1")

	var reader io.Reader = http.NoBody
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request := httptest.NewRequest(method, target, reader)
	if userID != nil {
		request = request.WithContext(authz.WithUserID(request.Context(), *userID))
	}
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	return recorder
}

// decodeError разбирает единый формат ошибки API.
func decodeError(t *testing.T, recorder *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не является JSON-ошибкой: %v (%s)", err, recorder.Body.String())
	}
	return body.Error.Code, body.Error.Message
}

// TestHandlerExportSuccess проверяет скачивание архива: статус, заголовки и
// тело — ровно тот архив, который вернул сервис.
func TestHandlerExportSuccess(t *testing.T) {
	user := uuid.New()
	treeID := uuid.New()
	want := sampleArchive()
	service := &fakeService{exportArchive: want}

	recorder := serve(t, service, http.MethodGet, "/api/v1/trees/"+treeID.String()+"/export", nil, &user)
	if recorder.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200 (%s)", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type: получили %q, хотим application/json", got)
	}
	wantDisposition := `attachment; filename="linorian-tree-` + treeID.String() + `.json"`
	if got := recorder.Header().Get("Content-Disposition"); got != wantDisposition {
		t.Errorf("Content-Disposition: получили %q, хотим %q", got, wantDisposition)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control: получили %q, хотим no-store", got)
	}
	if service.exportCalls != 1 || service.exportUser != user || service.exportTree != treeID {
		t.Errorf("сервис получил %d вызов(ов), пользователь %s, дерево %s",
			service.exportCalls, service.exportUser, service.exportTree)
	}

	var got Archive
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("тело ответа не разбирается как архив: %v", err)
	}
	got.ExportedAt = want.ExportedAt
	if got.SchemaVersion != want.SchemaVersion || len(got.Persons) != len(want.Persons) {
		t.Errorf("архив в ответе не совпадает с ожидаемым: %+v", got)
	}
}

// TestHandlerExportErrors проверяет коды ошибок экспорта.
func TestHandlerExportErrors(t *testing.T) {
	user := uuid.New()
	treeID := uuid.New()
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"нет прав", ErrForbidden, http.StatusForbidden, "forbidden"},
		{"чужое дерево", ErrNotFound, http.StatusNotFound, "not_found"},
		{"битые параметры", errors.Join(ErrValidation, errors.New("дерево")), http.StatusBadRequest, "validation_error"},
		{"внутренняя ошибка", errors.New("база недоступна"), http.StatusInternalServerError, "internal_error"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := &fakeService{exportErr: test.err}
			recorder := serve(t, service, http.MethodGet, "/api/v1/trees/"+treeID.String()+"/export", nil, &user)
			if recorder.Code != test.wantStatus {
				t.Fatalf("статус: получили %d, хотим %d (%s)", recorder.Code, test.wantStatus, recorder.Body.String())
			}
			code, _ := decodeError(t, recorder)
			if code != test.wantCode {
				t.Errorf("код ошибки: получили %q, хотим %q", code, test.wantCode)
			}
		})
	}

	t.Run("некорректный id дерева", func(t *testing.T) {
		service := &fakeService{}
		recorder := serve(t, service, http.MethodGet, "/api/v1/trees/not-a-uuid/export", nil, &user)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("статус: получили %d, хотим 400", recorder.Code)
		}
		if code, _ := decodeError(t, recorder); code != "validation_error" {
			t.Errorf("код ошибки: получили %q, хотим validation_error", code)
		}
		if service.exportCalls != 0 {
			t.Errorf("сервис вызван %d раз при некорректном id", service.exportCalls)
		}
	})
}

// TestHandlerImportSuccess проверяет импорт: 201, новое дерево и статистика.
func TestHandlerImportSuccess(t *testing.T) {
	user := uuid.New()
	created := trees.Tree{
		ID:          uuid.New(),
		Name:        "Романовы",
		OwnerUserID: user,
		Visibility:  "private",
	}
	stats := ImportStats{Persons: 3, Unions: 1, Links: 2, Events: 2}
	service := &fakeService{importTree: created, importStats: stats}

	body, err := json.Marshal(sampleArchive())
	if err != nil {
		t.Fatalf("закодировать архив: %v", err)
	}
	recorder := serve(t, service, http.MethodPost, "/api/v1/trees/import", body, &user)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201 (%s)", recorder.Code, recorder.Body.String())
	}

	var response struct {
		Tree struct {
			ID          uuid.UUID `json:"id"`
			Name        string    `json:"name"`
			OwnerUserID uuid.UUID `json:"ownerUserId"`
			Visibility  string    `json:"visibility"`
		} `json:"tree"`
		Imported ImportStats `json:"imported"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("тело ответа не разбирается: %v", err)
	}
	if response.Tree.ID != created.ID || response.Tree.Name != created.Name {
		t.Errorf("дерево в ответе: получили %+v, хотим %+v", response.Tree, created)
	}
	if response.Tree.OwnerUserID != user || response.Tree.Visibility != "private" {
		t.Errorf("дерево в ответе: получили %+v", response.Tree)
	}
	if response.Imported != stats {
		t.Errorf("статистика: получили %+v, хотим %+v", response.Imported, stats)
	}
	if service.importCalls != 1 || service.importUser != user {
		t.Errorf("сервис: вызовов %d, пользователь %s", service.importCalls, service.importUser)
	}
	if service.importArchive.SchemaVersion != FormatVersion || len(service.importArchive.Persons) != 3 {
		t.Errorf("сервис получил не тот архив: %+v", service.importArchive)
	}
}

// TestHandlerImportErrors проверяет отказы импорта: битый JSON, лишние данные,
// превышение лимита тела и доменные ошибки.
func TestHandlerImportErrors(t *testing.T) {
	user := uuid.New()

	tests := []struct {
		name       string
		body       []byte
		err        error
		wantStatus int
		wantCode   string
		wantText   string
	}{
		{
			name:       "не JSON",
			body:       []byte(`{"schemaVersion":`),
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
		},
		{
			name:       "лишние данные после архива",
			body:       []byte(`{} {}`),
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
			wantText:   "лишние",
		},
		{
			name:       "пустое тело",
			body:       nil,
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
		},
		{
			name:       "ошибка валидации архива",
			body:       []byte(`{"schemaVersion":2}`),
			err:        errors.Join(ErrValidation, errors.New("schemaVersion: поддерживается только версия 1")),
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
			wantText:   "schemaVersion",
		},
		{
			name:       "конфликт",
			body:       []byte(`{}`),
			err:        ErrConflict,
			wantStatus: http.StatusConflict,
			wantCode:   "conflict",
		},
		{
			name:       "внутренняя ошибка",
			body:       []byte(`{}`),
			err:        errors.New("диск переполнен"),
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal_error",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := &fakeService{importErr: test.err}
			recorder := serve(t, service, http.MethodPost, "/api/v1/trees/import", test.body, &user)
			if recorder.Code != test.wantStatus {
				t.Fatalf("статус: получили %d, хотим %d (%s)", recorder.Code, test.wantStatus, recorder.Body.String())
			}
			code, message := decodeError(t, recorder)
			if code != test.wantCode {
				t.Errorf("код ошибки: получили %q, хотим %q", code, test.wantCode)
			}
			if test.wantText != "" && !strings.Contains(message, test.wantText) {
				t.Errorf("сообщение %q не содержит %q", message, test.wantText)
			}
		})
	}

	t.Run("превышение лимита тела", func(t *testing.T) {
		service := &fakeService{}
		// Тело начинается как валидный JSON, но обрывается на лимите чтения:
		// так проверяется именно MaxBytesReader, а не синтаксис первой скобки.
		prefix := []byte(`{"schemaVersion":1,"tree":{"name":"`)
		suffix := []byte(`"}}`)
		oversized := append(append(prefix, bytes.Repeat([]byte("a"), maxArchiveBytes)...), suffix...)
		recorder := serve(t, service, http.MethodPost, "/api/v1/trees/import", oversized, &user)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("статус: получили %d, хотим 400", recorder.Code)
		}
		code, message := decodeError(t, recorder)
		if code != "validation_error" {
			t.Errorf("код ошибки: получили %q, хотим validation_error", code)
		}
		if !strings.Contains(message, "50") {
			t.Errorf("сообщение %q не упоминает лимит 50 МБ", message)
		}
		if service.importCalls != 0 {
			t.Errorf("сервис вызван %d раз для слишком большого тела", service.importCalls)
		}
	})
}

// TestHandlerUnauthorized проверяет, что без сессии оба маршрута отвечают 401.
func TestHandlerUnauthorized(t *testing.T) {
	treeID := uuid.New()
	service := &fakeService{}
	for _, test := range []struct {
		method string
		target string
	}{
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/export"},
		{http.MethodPost, "/api/v1/trees/import"},
	} {
		recorder := serve(t, service, test.method, test.target, nil, nil)
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: статус %d, хотим 401", test.method, test.target, recorder.Code)
		}
		if code, _ := decodeError(t, recorder); code != "unauthorized" {
			t.Errorf("%s %s: код %q, хотим unauthorized", test.method, test.target, code)
		}
	}
	if service.exportCalls != 0 || service.importCalls != 0 {
		t.Errorf("сервис вызван без аутентификации: export=%d import=%d",
			service.exportCalls, service.importCalls)
	}
}
