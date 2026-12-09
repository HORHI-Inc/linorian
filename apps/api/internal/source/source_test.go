package source_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/source"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// Сервис обязан реализовывать интерфейс, который использует HTTP-слой.
var _ source.ServiceAPI = (*source.Service)(nil)

// Пакет trees — штатная реализация RoleLookup для сборки API. Проверка
// компилятором фиксирует контракт между модулями.
var _ source.RoleLookup = (*trees.Service)(nil)

// fakeRoles подменяет проверку роли без базы.
type fakeRoles struct {
	role authz.Role
	err  error
}

func (f fakeRoles) RoleOf(context.Context, uuid.UUID, uuid.UUID) (authz.Role, error) {
	return f.role, f.err
}

// validationService — сервис без базы: проверки входа обязаны срабатывать до
// первого запроса к PostgreSQL, поэтому nil-пул здесь безопасен.
func validationService() *source.Service {
	return source.NewService(nil, nil, nil)
}

func assertValidation(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, source.ErrValidation) {
		t.Fatalf("ошибка = %v, хотим ErrValidation", err)
	}
}

func assertError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("ошибка = %v, хотим %v", got, want)
	}
}

func assertInternalError(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("ожидали ошибку сборки, получили nil")
	}
	for _, domain := range []error{
		source.ErrValidation, source.ErrNotFound, source.ErrForbidden, source.ErrConflict,
	} {
		if errors.Is(err, domain) {
			t.Fatalf("ошибка = %v, хотим внутреннюю ошибку сборки, а не доменную", err)
		}
	}
}

func TestCreateRepositoryValidation(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()
	valid := source.RepositoryInput{Kind: "archive", Name: "Архив"}

	tests := []struct {
		name    string
		actorID uuid.UUID
		treeID  uuid.UUID
		input   source.RepositoryInput
	}{
		{"пустой пользователь", uuid.Nil, treeID, valid},
		{"пустое дерево", actor, uuid.Nil, valid},
		{"неизвестный вид", actor, treeID, source.RepositoryInput{Kind: "archive_room", Name: "x"}},
		{"пустое название", actor, treeID, source.RepositoryInput{Name: "   "}},
		{"нулевой родитель", actor, treeID, source.RepositoryInput{Name: "x", ParentID: &uuid.Nil}},
		{"нулевое место", actor, treeID, source.RepositoryInput{Name: "x", PlaceID: &uuid.Nil}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().CreateRepository(context.Background(), tt.actorID, tt.treeID, tt.input)
			assertValidation(t, err)
		})
	}
}

func TestCreateRepositoryAccessBeforeDatabase(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()
	input := source.RepositoryInput{Kind: "archive", Name: "Архив"}

	t.Run("нет доступа — ErrNotFound", func(t *testing.T) {
		service := source.NewService(nil, fakeRoles{err: errors.New("нет доступа")}, nil)
		_, err := service.CreateRepository(context.Background(), actor, treeID, input)
		assertError(t, err, source.ErrNotFound)
	})

	t.Run("viewer не создаёт — ErrForbidden", func(t *testing.T) {
		service := source.NewService(nil, fakeRoles{role: authz.RoleViewer}, nil)
		_, err := service.CreateRepository(context.Background(), actor, treeID, input)
		assertError(t, err, source.ErrForbidden)
	})

	t.Run("без проверки прав — понятная ошибка, а не паника", func(t *testing.T) {
		_, err := validationService().CreateRepository(context.Background(), actor, treeID, input)
		assertInternalError(t, err)
	})
}

func TestCreateSourceValidation(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()
	valid := source.SourceInput{Kind: "document", Title: "Метрика"}

	tests := []struct {
		name    string
		actorID uuid.UUID
		treeID  uuid.UUID
		input   source.SourceInput
	}{
		{"пустой пользователь", uuid.Nil, treeID, valid},
		{"пустое дерево", actor, uuid.Nil, valid},
		{"неизвестный вид", actor, treeID, source.SourceInput{Kind: "letter", Title: "x"}},
		{"пустое название", actor, treeID, source.SourceInput{Title: "  "}},
		{"нулевой архив", actor, treeID, source.SourceInput{Title: "x", RepositoryID: &uuid.Nil}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().CreateSource(context.Background(), tt.actorID, tt.treeID, tt.input)
			assertValidation(t, err)
		})
	}
}

func TestCreateSourceAccessBeforeDatabase(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()
	input := source.SourceInput{Kind: "document", Title: "Метрика"}

	service := source.NewService(nil, fakeRoles{role: authz.RoleViewer}, nil)
	_, err := service.CreateSource(context.Background(), actor, treeID, input)
	assertError(t, err, source.ErrForbidden)

	service = source.NewService(nil, fakeRoles{err: errors.New("нет доступа")}, nil)
	_, err = service.CreateSource(context.Background(), actor, treeID, input)
	assertError(t, err, source.ErrNotFound)

	_, err = validationService().CreateSource(context.Background(), actor, treeID, input)
	assertInternalError(t, err)
}

func TestCreateCitationValidation(t *testing.T) {
	actor := uuid.New()
	sourceID := uuid.New()

	tests := []struct {
		name     string
		actorID  uuid.UUID
		sourceID uuid.UUID
		input    source.CitationInput
	}{
		{"пустой пользователь", uuid.Nil, sourceID, source.CitationInput{}},
		{"пустой источник", actor, uuid.Nil, source.CitationInput{}},
		{"битый fragment", actor, sourceID, source.CitationInput{Fragment: json.RawMessage(`{"x":`)}},
		{"fragment не JSON", actor, sourceID, source.CitationInput{Fragment: json.RawMessage(`координаты`)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().CreateCitation(context.Background(), tt.actorID, tt.sourceID, tt.input)
			assertValidation(t, err)
		})
	}
}

func TestReadValidation(t *testing.T) {
	ctx := context.Background()
	service := validationService()
	userID := uuid.New()
	treeID := uuid.New()
	entityID := uuid.New()

	_, err := service.GetRepository(ctx, uuid.Nil, entityID)
	assertValidation(t, err)
	_, err = service.GetRepository(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	_, err = service.GetSource(ctx, uuid.Nil, entityID)
	assertValidation(t, err)
	_, err = service.GetSource(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	_, err = service.GetCitation(ctx, uuid.Nil, entityID)
	assertValidation(t, err)
	_, err = service.GetCitation(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	_, err = service.ListRepositories(ctx, uuid.Nil, treeID)
	assertValidation(t, err)
	_, err = service.ListRepositories(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	_, err = service.ListSources(ctx, uuid.Nil, treeID)
	assertValidation(t, err)
	_, err = service.ListSources(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	_, err = service.SearchSources(ctx, uuid.Nil, treeID, "x")
	assertValidation(t, err)
	_, err = service.SearchSources(ctx, userID, uuid.Nil, "x")
	assertValidation(t, err)

	_, err = service.ListCitations(ctx, uuid.Nil, entityID)
	assertValidation(t, err)
	_, err = service.ListCitations(ctx, userID, uuid.Nil)
	assertValidation(t, err)
}

func TestUpdateDeleteValidation(t *testing.T) {
	ctx := context.Background()
	service := validationService()
	userID := uuid.New()
	entityID := uuid.New()

	_, err := service.UpdateRepository(ctx, uuid.Nil, entityID, source.RepositoryInput{Name: "x"})
	assertValidation(t, err)
	_, err = service.UpdateRepository(ctx, userID, uuid.Nil, source.RepositoryInput{Name: "x"})
	assertValidation(t, err)
	_, err = service.UpdateRepository(ctx, userID, entityID, source.RepositoryInput{})
	assertValidation(t, err)

	_, err = service.UpdateSource(ctx, uuid.Nil, entityID, source.SourceInput{Title: "x"})
	assertValidation(t, err)
	_, err = service.UpdateSource(ctx, userID, uuid.Nil, source.SourceInput{Title: "x"})
	assertValidation(t, err)
	_, err = service.UpdateSource(ctx, userID, entityID, source.SourceInput{})
	assertValidation(t, err)

	_, err = service.UpdateCitation(ctx, uuid.Nil, entityID, source.CitationInput{})
	assertValidation(t, err)
	_, err = service.UpdateCitation(ctx, userID, uuid.Nil, source.CitationInput{})
	assertValidation(t, err)
	_, err = service.UpdateCitation(ctx, userID, entityID, source.CitationInput{
		Fragment: json.RawMessage(`{`),
	})
	assertValidation(t, err)

	assertValidation(t, service.DeleteRepository(ctx, uuid.Nil, entityID))
	assertValidation(t, service.DeleteRepository(ctx, userID, uuid.Nil))
	assertValidation(t, service.DeleteSource(ctx, uuid.Nil, entityID))
	assertValidation(t, service.DeleteSource(ctx, userID, uuid.Nil))
	assertValidation(t, service.DeleteCitation(ctx, uuid.Nil, entityID))
	assertValidation(t, service.DeleteCitation(ctx, userID, uuid.Nil))
}

func TestListAccessBeforeDatabase(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	treeID := uuid.New()

	denied := source.NewService(nil, fakeRoles{err: errors.New("нет доступа")}, nil)
	_, err := denied.ListRepositories(ctx, userID, treeID)
	assertError(t, err, source.ErrNotFound)
	_, err = denied.ListSources(ctx, userID, treeID)
	assertError(t, err, source.ErrNotFound)
	_, err = denied.SearchSources(ctx, userID, treeID, "x")
	assertError(t, err, source.ErrNotFound)
}
