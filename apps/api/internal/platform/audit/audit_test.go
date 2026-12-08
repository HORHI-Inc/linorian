package audit_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/audit"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Боевой Execer — пул pgx; компилятор подтверждает, что интерфейс ему
// подходит и wiring может передать пул в New.
var _ audit.Execer = (*pgxpool.Pool)(nil)

type execCall struct {
	sql  string
	args []any
}

// fakeExecer запоминает вызовы и возвращает заранее заданную ошибку.
type fakeExecer struct {
	calls []execCall
	err   error
}

func (f *fakeExecer) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	f.calls = append(f.calls, execCall{sql: sql, args: append([]any(nil), args...)})
	return pgconn.NewCommandTag("INSERT 0 1"), f.err
}

func TestRecordWritesEvent(t *testing.T) {
	treeID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	actorID := uuid.MustParse("22222222-2222-4222-8222-222222222222")
	subjectID := uuid.MustParse("33333333-3333-4333-8333-333333333333")

	fake := &fakeExecer{}
	logger := audit.New(fake)

	err := logger.Record(context.Background(), audit.Event{
		TreeID:      &treeID,
		ActorID:     &actorID,
		Action:      "member.add",
		SubjectType: "member",
		SubjectID:   subjectID.String(),
		Result:      "ok",
		Metadata:    map[string]any{"role": "editor"},
	})
	if err != nil {
		t.Fatalf("Record: неожиданная ошибка: %v", err)
	}

	if len(fake.calls) != 1 {
		t.Fatalf("Exec: получили %d вызовов, хотим 1", len(fake.calls))
	}
	call := fake.calls[0]

	for _, want := range []string{
		"INSERT INTO security_audit_event",
		"(tree_id, actor_user_id, action, subject_type, subject_id, result, metadata)",
		"VALUES ($1, $2, $3, $4, $5, $6, $7)",
	} {
		if !strings.Contains(call.sql, want) {
			t.Errorf("SQL не содержит %q:\n%s", want, call.sql)
		}
	}
	if strings.Contains(call.sql, "member.add") {
		t.Errorf("значения не должны склеиваться с текстом SQL:\n%s", call.sql)
	}

	if len(call.args) != 7 {
		t.Fatalf("аргументов: получили %d, хотим 7", len(call.args))
	}
	wantArgs := []any{
		pgtype.UUID{Bytes: treeID, Valid: true},
		pgtype.UUID{Bytes: actorID, Valid: true},
		"member.add", "member", subjectID.String(), "ok",
	}
	for i, want := range wantArgs {
		if got := call.args[i]; !reflect.DeepEqual(got, want) {
			t.Errorf("args[%d]: получили %#v, хотим %#v", i, got, want)
		}
	}

	metadata := metadataArg(t, call.args[6])
	if len(metadata) != 1 || metadata["role"] != "editor" {
		t.Errorf("metadata: получили %#v, хотим map[role:editor]", metadata)
	}
}

func TestRecordDefaults(t *testing.T) {
	fake := &fakeExecer{}
	logger := audit.New(fake)

	err := logger.Record(context.Background(), audit.Event{Action: "auth.login"})
	if err != nil {
		t.Fatalf("Record: неожиданная ошибка: %v", err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("Exec: получили %d вызовов, хотим 1", len(fake.calls))
	}
	args := fake.calls[0].args

	if len(args) != 7 {
		t.Fatalf("аргументов: получили %d, хотим 7", len(args))
	}
	if args[0] != nil {
		t.Errorf("tree_id без дерева: получили %#v, хотим NULL (nil)", args[0])
	}
	if args[1] != nil {
		t.Errorf("actor_user_id без актора: получили %#v, хотим NULL (nil)", args[1])
	}
	if args[3] != "" {
		t.Errorf("subject_type по умолчанию: получили %#v, хотим пустую строку", args[3])
	}
	if args[4] != "" {
		t.Errorf("subject_id по умолчанию: получили %#v, хотим пустую строку", args[4])
	}
	if args[5] != "ok" {
		t.Errorf("result по умолчанию: получили %#v, хотим %q", args[5], "ok")
	}

	raw, ok := args[6].([]byte)
	if !ok {
		t.Fatalf("metadata: получили %T, хотим []byte с JSON", args[6])
	}
	if string(raw) != "{}" {
		t.Errorf("metadata по умолчанию: получили %q, хотим %q", raw, "{}")
	}
}

func TestRecordEmptyAction(t *testing.T) {
	for _, action := range []string{"", "   "} {
		fake := &fakeExecer{}
		logger := audit.New(fake)

		err := logger.Record(context.Background(), audit.Event{Action: action})
		if !errors.Is(err, audit.ErrEmptyAction) {
			t.Fatalf("Record(%q): получили ошибку %v, хотим ErrEmptyAction", action, err)
		}
		if len(fake.calls) != 0 {
			t.Errorf("Record(%q): Exec получили %d вызовов, а пустое действие не пишется", action, len(fake.calls))
		}
	}
}

func TestRecordReturnsExecError(t *testing.T) {
	wantErr := errors.New("нет соединения с базой")
	fake := &fakeExecer{err: wantErr}
	logger := audit.New(fake)

	err := logger.Record(context.Background(), audit.Event{Action: "tree.create"})
	if !errors.Is(err, wantErr) {
		t.Fatalf("Record: получили ошибку %v, хотим обёрнутую %v", err, wantErr)
	}
	if len(fake.calls) != 1 {
		t.Errorf("Exec: получили %d вызовов, хотим 1", len(fake.calls))
	}
}

func TestRecordRejectsUnsupportedMetadata(t *testing.T) {
	fake := &fakeExecer{}
	logger := audit.New(fake)

	err := logger.Record(context.Background(), audit.Event{
		Action:   "tree.create",
		Metadata: map[string]any{"bad": make(chan int)},
	})
	if err == nil {
		t.Fatal("Record: неожиданно nil для metadata, которую нельзя сериализовать")
	}
	if len(fake.calls) != 0 {
		t.Errorf("Exec: получили %d вызовов, хотим 0", len(fake.calls))
	}
}

func TestSafeMetadataDropsSensitiveKeys(t *testing.T) {
	input := map[string]string{
		"email":      "person@example.com",
		"Email":      "person@example.com",
		" password ": "secret",
		"TOKEN":      "abc",
		"ip":         "203.0.113.10",
		"role":       "editor",
		"reason":     "invite",
	}

	got := audit.SafeMetadata(input)

	for _, key := range []string{"email", "Email", " password ", "TOKEN", "ip"} {
		if _, ok := got[key]; ok {
			t.Errorf("SafeMetadata: чувствительный ключ %q попал в результат", key)
		}
	}
	if len(got) != 2 {
		t.Fatalf("SafeMetadata: получили %d ключей, хотим 2: %#v", len(got), got)
	}
	if got["role"] != "editor" {
		t.Errorf("SafeMetadata: role = %#v, хотим \"editor\"", got["role"])
	}
	if got["reason"] != "invite" {
		t.Errorf("SafeMetadata: reason = %#v, хотим \"invite\"", got["reason"])
	}
	if _, ok := input["email"]; !ok {
		t.Error("SafeMetadata: исходная map не должна меняться")
	}
}

func TestSafeMetadataNil(t *testing.T) {
	got := audit.SafeMetadata(nil)
	if got == nil {
		t.Fatal("SafeMetadata(nil) вернула nil, а нужен пустой объект")
	}
	if len(got) != 0 {
		t.Errorf("SafeMetadata(nil): получили %#v, хотим пустую map", got)
	}
}

// metadataArg разбирает аргумент metadata: Record передаёт готовый JSON.
func metadataArg(t *testing.T, arg any) map[string]any {
	t.Helper()
	raw, ok := arg.([]byte)
	if !ok {
		t.Fatalf("metadata: получили %T, хотим []byte с JSON", arg)
	}
	var metadata map[string]any
	if err := json.Unmarshal(raw, &metadata); err != nil {
		t.Fatalf("metadata не разбирается как JSON: %v; %q", err, raw)
	}
	return metadata
}
