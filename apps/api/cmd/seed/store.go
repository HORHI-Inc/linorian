package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// errUserNotFound — учётная запись с указанным email не найдена. Отдельная
// ошибка, чтобы ensureUser отличал «нет пользователя» от сбоя базы.
var errUserNotFound = errors.New("seed: пользователь не найден")

// pgUsers — учётные записи поверх PostgreSQL. Регистрация делегируется
// identity.Service: нормализация email, проверка пароля и argon2id должны быть
// те же, что в API. Поиск по email — явный SQL: отдельного метода в identity
// пока нет, а трогать чужой модуль эта часть не должна.
type pgUsers struct {
	pool     *pgxpool.Pool
	identity *identity.Service
}

// newPGUsers собирает репозиторий учётных записей.
func newPGUsers(pool *pgxpool.Pool) *pgUsers {
	return &pgUsers{pool: pool, identity: identity.NewService(pool)}
}

// FindByEmail ищет пользователя без учёта регистра email, как уникальный
// индекс app_user (lower(email)). Пароль и хэш не читаются.
func (u *pgUsers) FindByEmail(ctx context.Context, email string) (identity.User, error) {
	const query = `
SELECT id, email, display_name, is_platform_admin, created_at
FROM app_user
WHERE lower(email) = lower($1)`

	var user identity.User
	err := u.pool.QueryRow(ctx, query, strings.TrimSpace(email)).
		Scan(&user.ID, &user.Email, &user.DisplayName, &user.IsPlatformAdmin, &user.CreatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return identity.User{}, errUserNotFound
	case err != nil:
		return identity.User{}, fmt.Errorf("найти пользователя: %w", err)
	}
	return user, nil
}

// Register создаёт учётную запись через identity.Service.
func (u *pgUsers) Register(ctx context.Context, email, password, displayName string) (identity.User, error) {
	return u.identity.Register(ctx, email, password, displayName)
}

// pgTrees — деревья поверх PostgreSQL. Идемпотентность seed определяет по
// владельцу и имени дерева: участие других пользователей не учитывается,
// потому что импорт всегда создаёт дерево текущего владельца.
type pgTrees struct {
	pool *pgxpool.Pool
}

// newPGTrees собирает репозиторий деревьев.
func newPGTrees(pool *pgxpool.Pool) *pgTrees {
	return &pgTrees{pool: pool}
}

// FindByName возвращает id первого дерева пользователя с именем name. Сравнение
// без учёта регистра и крайних пробелов: «Романовы» и « романовы » — одно и то
// же дерево для повторного запуска.
func (t *pgTrees) FindByName(ctx context.Context, userID uuid.UUID, name string) (uuid.UUID, bool, error) {
	const query = `
SELECT id
FROM tree
WHERE owner_user_id = $1 AND lower(btrim(name)) = lower(btrim($2))
ORDER BY created_at, id
LIMIT 1`

	var id uuid.UUID
	err := t.pool.QueryRow(ctx, query, userID, strings.TrimSpace(name)).Scan(&id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return uuid.Nil, false, nil
	case err != nil:
		return uuid.Nil, false, fmt.Errorf("найти дерево пользователя: %w", err)
	}
	return id, true, nil
}
