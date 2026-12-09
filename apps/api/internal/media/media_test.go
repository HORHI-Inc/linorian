package media_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/media"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// Пакет trees — штатная реализация RoleLookup для сборки API. Проверка
// компилятором фиксирует контракт между модулями.
var _ media.RoleLookup = (*trees.Service)(nil)

// fakeRoles подменяет проверку роли без базы.
type fakeRoles struct {
	role authz.Role
	err  error
}

func (f fakeRoles) RoleOf(context.Context, uuid.UUID, uuid.UUID) (authz.Role, error) {
	return f.role, f.err
}

// validationService — сервис без базы и хранилища: проверки входа обязаны
// срабатывать до первого запроса к PostgreSQL и до записи файла, поэтому
// nil-пул здесь безопасен.
func validationService(role authz.Role) *media.Service {
	return media.NewService(nil, fakeRoles{role: role}, nil, nil)
}

func assertError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("ошибка = %v, хотим %v", got, want)
	}
}

func TestUploadValidationBeforeDatabase(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()

	tests := []struct {
		name    string
		actorID uuid.UUID
		treeID  uuid.UUID
		input   media.UploadInput
		reader  io.Reader
	}{
		{"пустой пользователь", uuid.Nil, treeID, media.UploadInput{}, strings.NewReader("file")},
		{"пустое дерево", actor, uuid.Nil, media.UploadInput{}, strings.NewReader("file")},
		{"неизвестный тип медиа", actor, treeID, media.UploadInput{Kind: "scan"}, strings.NewReader("file")},
		{"пустой поток", actor, treeID, media.UploadInput{}, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := validationService(authz.RoleEditor).Upload(
				context.Background(), tt.actorID, tt.treeID, tt.input, tt.reader)
			assertError(t, err, media.ErrValidation)
		})
	}
}

func TestUploadRejectsUnsupportedMime(t *testing.T) {
	_, _, err := validationService(authz.RoleEditor).Upload(
		context.Background(), uuid.New(), uuid.New(), media.UploadInput{},
		strings.NewReader("обычный текст, не документ и не изображение"))
	assertError(t, err, media.ErrValidation)
}

func TestUploadRejectsEmptyFile(t *testing.T) {
	_, _, err := validationService(authz.RoleEditor).Upload(
		context.Background(), uuid.New(), uuid.New(), media.UploadInput{},
		strings.NewReader(""))
	assertError(t, err, media.ErrValidation)
}

func TestUploadRejectsTooLargeFile(t *testing.T) {
	// Содержимое не важно: лимит проверяется до определения MIME.
	body := strings.NewReader(strings.Repeat("x", int(media.MaxUploadBytes)+1))
	_, _, err := validationService(authz.RoleEditor).Upload(
		context.Background(), uuid.New(), uuid.New(), media.UploadInput{}, body)
	assertError(t, err, media.ErrTooLarge)
}

func TestUploadAccessBeforeStorage(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()
	valid := media.UploadInput{}

	t.Run("нет доступа — ErrNotFound", func(t *testing.T) {
		service := media.NewService(nil, fakeRoles{err: errors.New("нет доступа")}, nil, nil)
		_, _, err := service.Upload(context.Background(), actor, treeID, valid,
			strings.NewReader("\x89PNG\r\n\x1a\n"))
		assertError(t, err, media.ErrNotFound)
	})

	t.Run("viewer не загружает — ErrForbidden", func(t *testing.T) {
		service := media.NewService(nil, fakeRoles{role: authz.RoleViewer}, nil, nil)
		_, _, err := service.Upload(context.Background(), actor, treeID, valid,
			strings.NewReader("\x89PNG\r\n\x1a\n"))
		assertError(t, err, media.ErrForbidden)
	})

	t.Run("без проверки прав — понятная ошибка, а не паника", func(t *testing.T) {
		service := media.NewService(nil, nil, nil, nil)
		_, _, err := service.Upload(context.Background(), actor, treeID, valid,
			strings.NewReader("\x89PNG\r\n\x1a\n"))
		if err == nil {
			t.Fatal("ожидали ошибку без RoleLookup")
		}
	})
}

func TestMethodsValidateIDs(t *testing.T) {
	actor := uuid.New()
	mediaID := uuid.New()
	service := validationService(authz.RoleEditor)

	if _, err := service.Get(context.Background(), uuid.Nil, mediaID); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("Get с пустым пользователем = %v", err)
	}
	if _, err := service.Get(context.Background(), actor, uuid.Nil); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("Get с пустым объектом = %v", err)
	}
	if _, err := service.List(context.Background(), actor, uuid.Nil, ""); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("List с пустым деревом = %v", err)
	}
	if _, err := service.List(context.Background(), actor, uuid.New(), "scan"); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("List с неизвестным kind = %v", err)
	}
	if _, err := service.Update(context.Background(), actor, uuid.Nil, media.UpdateInput{}); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("Update с пустым объектом = %v", err)
	}
	if _, err := service.Update(context.Background(), actor, mediaID, media.UpdateInput{SourceID: &uuid.Nil}); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("Update с нулевым источником = %v", err)
	}
	if _, err := service.Link(context.Background(), actor, mediaID, media.LinkInput{TargetType: "scan", TargetID: uuid.New()}); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("Link с неизвестной целью = %v", err)
	}
	if _, err := service.Link(context.Background(), actor, mediaID, media.LinkInput{TargetType: "person", TargetID: uuid.Nil}); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("Link с пустой целью = %v", err)
	}
	if _, err := service.Link(context.Background(), actor, mediaID, media.LinkInput{TargetType: "person", TargetID: uuid.New(), Role: "cover"}); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("Link с неизвестной ролью = %v", err)
	}
	if err := service.Unlink(context.Background(), actor, mediaID, "person", uuid.New(), "cover"); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("Unlink с неизвестной ролью = %v", err)
	}
	if _, _, err := service.Content(context.Background(), uuid.Nil, mediaID); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("Content с пустым пользователем = %v", err)
	}
}
