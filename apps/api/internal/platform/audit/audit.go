// Package audit пишет события безопасности в таблицу security_audit_event.
//
// Аудит — след операции, а не её часть: сбой записи журнала не должен ронять
// уже выполненную бизнес-операцию. Поэтому Record возвращает ошибку, но
// решение, что с ней делать, остаётся за вызывающей стороной. Правило такое:
// ошибку аудита логируют (вместе с request ID) и продолжают работу; если по
// требованию событие обязано быть записано (например, аварийный доступ),
// вызывающая сторона сама решает считать ошибку фатальной. Асинхронной
// записи в пакете нет: событие пишется синхронно, чтобы не потерять его при
// падении процесса, а вынос Record в горутину — ответственность вызывающего.
//
// В metadata не пишутся персональные данные. Допустимы обезличенные метки
// (роль, код причины, идентификатор приглашения); email, пароли, токены и
// IP-адреса в журнал не передаются. SafeMetadata отбрасывает ключи email,
// password, token и ip — это страховка от случайной утечки, а не разрешение
// писать любые другие персональные данные.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrEmptyAction — событие без кода действия не записывается: строка без
// action бесполезна для разбора инцидентов, а колонка action в базе NOT NULL.
var ErrEmptyAction = errors.New("audit: пустой код действия")

// Execer — минимальный контракт записи события. Ему удовлетворяет
// *pgxpool.Pool, поэтому в бою Logger получает пул, а в тестах — фейк.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Event — одно событие аудита.
type Event struct {
	TreeID      *uuid.UUID     // дерево; nil — действие вне дерева (вход, выход)
	ActorID     *uuid.UUID     // пользователь-актор; nil — действие без учётной записи
	Action      string         // обязательный код: tree.create, member.invite, auth.login_failed
	SubjectType string         // тип объекта: tree, member, invitation; пусто — объект не указан
	SubjectID   string         // идентификатор объекта в текстовом виде
	Result      string         // результат: ok или отказ; пусто — "ok"
	Metadata    map[string]any // обезличенные детали; nil — {}
}

// Logger пишет события в security_audit_event.
type Logger struct {
	db Execer
}

// New создаёт журнал поверх пула или другого Execer.
func New(db Execer) *Logger {
	return &Logger{db: db}
}

// insertSQL — параметризованная вставка: значения не склеиваются с текстом
// запроса. created_at и id заполняет база.
const insertSQL = `INSERT INTO security_audit_event
	(tree_id, actor_user_id, action, subject_type, subject_id, result, metadata)
VALUES ($1, $2, $3, $4, $5, $6, $7)`

// Record записывает событие и возвращает ошибку записи.
//
// Пустой Action (в том числе из одних пробелов) — ErrEmptyAction, строка при
// этом не пишется. Пустой Result заменяется на "ok", nil Metadata — на пустой
// объект {}. Ошибку базы Record не проглатывает, а оборачивает: вызывающая
// сторона логирует её и решает, отменять ли операцию (см. правило в описании
// пакета).
func (l *Logger) Record(ctx context.Context, e Event) error {
	if strings.TrimSpace(e.Action) == "" {
		return ErrEmptyAction
	}

	result := e.Result
	if result == "" {
		result = "ok"
	}

	metadata := e.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}
	rawMetadata, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("audit: metadata события %q: %w", e.Action, err)
	}

	// Аргументы держим простыми: uuid.UUID или nil (SQL NULL). pgx кодирует
	// google/uuid через driver.Valuer, поэтому указатель на него не нужен.
	treeID := nullableUUID(e.TreeID)
	actorID := nullableUUID(e.ActorID)

	if _, err := l.db.Exec(ctx, insertSQL, treeID, actorID, e.Action, e.SubjectType, e.SubjectID, result, rawMetadata); err != nil {
		return fmt.Errorf("audit: запись события %q: %w", e.Action, err)
	}
	return nil
}

// nullableUUID превращает необязательный идентификатор в аргумент запроса:
// nil — SQL NULL, значение — uuid.UUID.
func nullableUUID(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return pgtype.UUID{Bytes: *id, Valid: true}
}

// sensitiveMetadataKeys — ключи metadata, которые никогда не попадают в журнал:
// адрес почты, пароль, токен и IP-адрес. Сравнение без учёта регистра.
var sensitiveMetadataKeys = map[string]struct{}{
	"email":    {},
	"password": {},
	"token":    {},
	"ip":       {},
}

// SafeMetadata собирает metadata для Event, отбрасывая чувствительные ключи
// email, password, token и ip. Ключи сравниваются без учёта регистра и
// окружающих пробелов; имена остальных ключей сохраняются как есть.
//
// Это страховка от случайной утечки, а не разрешение передавать персональные
// данные: в журнал по-прежнему идут только обезличенные метки. Вложенные
// значения функция не разбирает — за их содержимое отвечает вызывающий код.
// Для nil возвращается пустая, но не nil map, чтобы Record записал {}.
func SafeMetadata(m map[string]string) map[string]any {
	safe := make(map[string]any, len(m))
	for key, value := range m {
		if _, blocked := sensitiveMetadataKeys[strings.ToLower(strings.TrimSpace(key))]; blocked {
			continue
		}
		safe[key] = value
	}
	return safe
}
