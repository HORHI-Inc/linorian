package media_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/media"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

// fakeService подменяет сервис медиа в тестах HTTP-слоя. Заполняются только
// функции, которые тест действительно вызывает.
type fakeService struct {
	upload  func(ctx context.Context, actorID, treeID uuid.UUID, in media.UploadInput, r io.Reader) (media.Object, bool, error)
	get     func(ctx context.Context, userID, mediaID uuid.UUID) (media.Object, error)
	list    func(ctx context.Context, userID, treeID uuid.UUID, kind string) ([]media.Object, error)
	update  func(ctx context.Context, actorID, mediaID uuid.UUID, in media.UpdateInput) (media.Object, error)
	remove  func(ctx context.Context, actorID, mediaID uuid.UUID) error
	link    func(ctx context.Context, actorID, mediaID uuid.UUID, in media.LinkInput) (media.Link, error)
	unlink  func(ctx context.Context, actorID, mediaID uuid.UUID, targetType string, targetID uuid.UUID, role string) error
	content func(ctx context.Context, userID, mediaID uuid.UUID) (io.ReadCloser, media.Object, error)
}

func (f fakeService) Upload(ctx context.Context, actorID, treeID uuid.UUID, in media.UploadInput, r io.Reader) (media.Object, bool, error) {
	if f.upload == nil {
		return media.Object{}, false, context.Canceled
	}
	return f.upload(ctx, actorID, treeID, in, r)
}

func (f fakeService) Get(ctx context.Context, userID, mediaID uuid.UUID) (media.Object, error) {
	if f.get == nil {
		return media.Object{}, context.Canceled
	}
	return f.get(ctx, userID, mediaID)
}

func (f fakeService) List(ctx context.Context, userID, treeID uuid.UUID, kind string) ([]media.Object, error) {
	if f.list == nil {
		return nil, context.Canceled
	}
	return f.list(ctx, userID, treeID, kind)
}

func (f fakeService) Update(ctx context.Context, actorID, mediaID uuid.UUID, in media.UpdateInput) (media.Object, error) {
	if f.update == nil {
		return media.Object{}, context.Canceled
	}
	return f.update(ctx, actorID, mediaID, in)
}

func (f fakeService) Delete(ctx context.Context, actorID, mediaID uuid.UUID) error {
	if f.remove == nil {
		return context.Canceled
	}
	return f.remove(ctx, actorID, mediaID)
}

func (f fakeService) Link(ctx context.Context, actorID, mediaID uuid.UUID, in media.LinkInput) (media.Link, error) {
	if f.link == nil {
		return media.Link{}, context.Canceled
	}
	return f.link(ctx, actorID, mediaID, in)
}

func (f fakeService) Unlink(ctx context.Context, actorID, mediaID uuid.UUID, targetType string, targetID uuid.UUID, role string) error {
	if f.unlink == nil {
		return context.Canceled
	}
	return f.unlink(ctx, actorID, mediaID, targetType, targetID, role)
}

func (f fakeService) Content(ctx context.Context, userID, mediaID uuid.UUID) (io.ReadCloser, media.Object, error) {
	if f.content == nil {
		return nil, media.Object{}, context.Canceled
	}
	return f.content(ctx, userID, mediaID)
}

// authenticated добавляет пользователя так, как это делает middleware сессии.
func authenticated(r *http.Request) *http.Request {
	return r.WithContext(authz.WithUserID(r.Context(), uuid.New()))
}

// newMux собирает обработчик медиа на собственном mux с префиксом /api/v1.
func newMux(service media.ServiceAPI) *http.ServeMux {
	mux := http.NewServeMux()
	media.NewHandler(service).Register(mux, "/api/v1")
	return mux
}

func TestContentHeadersAndNotModified(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	object := media.Object{
		ID:           uuid.New(),
		TreeID:       uuid.New(),
		Kind:         "photo",
		OriginalName: "фото 1.png",
		Mime:         "image/png",
		SizeBytes:    4,
		SHA256:       sum,
	}
	service := fakeService{content: func(context.Context, uuid.UUID, uuid.UUID) (io.ReadCloser, media.Object, error) {
		return io.NopCloser(strings.NewReader("data")), object, nil
	}}
	mux := newMux(service)
	path := "/api/v1/media/" + object.ID.String() + "/content"

	req := authenticated(httptest.NewRequest(http.MethodGet, path, nil))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "data" {
		t.Fatalf("тело = %q, хотим data", body)
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("ETag"); got != `"`+sum+`"` {
		t.Fatalf("ETag = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "private" {
		t.Fatalf("Cache-Control = %q, хотим private", got)
	}
	disposition := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(disposition, "inline") {
		t.Fatalf("Content-Disposition = %q, хотим inline", disposition)
	}
	if !strings.Contains(disposition, "filename") {
		t.Fatalf("Content-Disposition = %q без имени файла", disposition)
	}

	second := authenticated(httptest.NewRequest(http.MethodGet, path, nil))
	second.Header.Set("If-None-Match", `"`+sum+`"`)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, second)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("повторный GET с If-None-Match = %d, хотим 304", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 с телом %q", rec.Body.String())
	}
}

func TestUploadTooLargeIs413(t *testing.T) {
	service := fakeService{upload: func(context.Context, uuid.UUID, uuid.UUID, media.UploadInput, io.Reader) (media.Object, bool, error) {
		return media.Object{}, false, media.ErrTooLarge
	}}
	mux := newMux(service)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "scan.png")
	if err != nil {
		t.Fatalf("multipart: %v", err)
	}
	if _, err := part.Write([]byte("\x89PNG\r\n\x1a\n")); err != nil {
		t.Fatalf("multipart: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("multipart: %v", err)
	}

	req := authenticated(httptest.NewRequest(http.MethodPost,
		"/api/v1/trees/"+uuid.NewString()+"/media", &body))
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("статус = %d, хотим 413: %s", rec.Code, rec.Body.String())
	}
	var response httpx.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("разобрать ошибку: %v", err)
	}
	if response.Error.Code != "request_too_large" {
		t.Fatalf("код ошибки = %q, хотим request_too_large", response.Error.Code)
	}
}

func TestUploadStatusCreatedAndDedup(t *testing.T) {
	object := media.Object{ID: uuid.New(), TreeID: uuid.New(), Kind: "photo", Mime: "image/png"}
	created := true
	service := fakeService{upload: func(_ context.Context, _ uuid.UUID, _ uuid.UUID, in media.UploadInput, r io.Reader) (media.Object, bool, error) {
		if in.OriginalName != "photo.png" {
			t.Errorf("OriginalName = %q", in.OriginalName)
		}
		if _, err := io.ReadAll(r); err != nil {
			t.Errorf("прочитать файл: %v", err)
		}
		return object, created, nil
	}}
	mux := newMux(service)

	upload := func() *httptest.ResponseRecorder {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, _ := writer.CreateFormFile("file", "photo.png")
		_, _ = part.Write([]byte("\x89PNG\r\n\x1a\n"))
		_ = writer.Close()
		req := authenticated(httptest.NewRequest(http.MethodPost,
			"/api/v1/trees/"+object.TreeID.String()+"/media", &body))
		req.Header.Set("Content-Type", writer.FormDataContentType())
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	if rec := upload(); rec.Code != http.StatusCreated {
		t.Fatalf("новая загрузка = %d, хотим 201: %s", rec.Code, rec.Body.String())
	}
	created = false
	if rec := upload(); rec.Code != http.StatusOK {
		t.Fatalf("дедупликация = %d, хотим 200: %s", rec.Code, rec.Body.String())
	}
}

func TestUnlinkPassesQueryParameters(t *testing.T) {
	mediaID := uuid.New()
	targetID := uuid.New()
	var gotType, gotRole string
	var gotTarget uuid.UUID
	service := fakeService{unlink: func(_ context.Context, _ uuid.UUID, gotMediaID uuid.UUID, targetType string, targetID uuid.UUID, role string) error {
		if gotMediaID != mediaID {
			t.Errorf("mediaID = %v", gotMediaID)
		}
		gotType, gotTarget, gotRole = targetType, targetID, role
		return nil
	}}
	mux := newMux(service)

	url := "/api/v1/media/" + mediaID.String() + "/links?targetType=person&targetId=" +
		targetID.String() + "&role=portrait"
	req := authenticated(httptest.NewRequest(http.MethodDelete, url, nil))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус = %d, хотим 204: %s", rec.Code, rec.Body.String())
	}
	if gotType != "person" || gotTarget != targetID || gotRole != "portrait" {
		t.Fatalf("параметры Unlink = %q, %v, %q", gotType, gotTarget, gotRole)
	}
}

func TestUnauthorizedAndNotFound(t *testing.T) {
	mux := newMux(fakeService{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/media/"+uuid.NewString(), nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("без сессии = %d, хотим 401", rec.Code)
	}

	service := fakeService{get: func(context.Context, uuid.UUID, uuid.UUID) (media.Object, error) {
		return media.Object{}, media.ErrNotFound
	}}
	mux = newMux(service)
	req = authenticated(httptest.NewRequest(http.MethodGet, "/api/v1/media/"+uuid.NewString(), nil))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("чужой объект = %d, хотим 404", rec.Code)
	}
}
