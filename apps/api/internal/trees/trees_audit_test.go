package trees_test

import (
	"context"
	"errors"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/audit"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// countingExecer считает записи аудита и ничего не хранит.
type countingExecer struct {
	calls int
}

func (c *countingExecer) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	c.calls++
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

// TestServiceWithoutAudit: без SetAudit сервис работает как раньше и не
// обращается к журналу. Проверяется на ошибке валидации, которая срабатывает
// до первого запроса к базе.
func TestServiceWithoutAudit(t *testing.T) {
	t.Parallel()

	svc := trees.NewService(nil)
	if _, err := svc.Create(context.Background(), uuid.New(), "   "); !errors.Is(err, trees.ErrValidation) {
		t.Fatalf("Create с пустым именем: получили ошибку %v, хотим ErrValidation", err)
	}
}

// TestSetAuditNil: SetAudit(nil) означает «журнала нет» и не должен ломать
// операции, падающие до базы.
func TestSetAuditNil(t *testing.T) {
	t.Parallel()

	svc := trees.NewService(nil)
	svc.SetAudit(nil)
	if _, err := svc.Create(context.Background(), uuid.New(), "  "); !errors.Is(err, trees.ErrValidation) {
		t.Fatalf("Create с пустым именем: получили ошибку %v, хотим ErrValidation", err)
	}
}

// TestFailedOperationsWriteNoAudit: отказ операции не должен оставлять следа в
// журнале — события пишутся только после успешного действия.
func TestFailedOperationsWriteNoAudit(t *testing.T) {
	t.Parallel()

	fake := &countingExecer{}
	svc := trees.NewService(nil)
	svc.SetAudit(audit.New(fake))
	ctx := context.Background()

	if _, err := svc.Create(ctx, uuid.New(), ""); !errors.Is(err, trees.ErrValidation) {
		t.Fatalf("Create: получили ошибку %v, хотим ErrValidation", err)
	}
	if _, err := svc.Rename(ctx, uuid.New(), uuid.New(), ""); !errors.Is(err, trees.ErrValidation) {
		t.Fatalf("Rename: получили ошибку %v, хотим ErrValidation", err)
	}
	if err := svc.SetRole(ctx, uuid.New(), uuid.New(), uuid.New(), "owner"); !errors.Is(err, trees.ErrValidation) {
		t.Fatalf("SetRole: получили ошибку %v, хотим ErrValidation", err)
	}
	if fake.calls != 0 {
		t.Errorf("отказ операции записал %d событий аудита, хотим 0", fake.calls)
	}
}
