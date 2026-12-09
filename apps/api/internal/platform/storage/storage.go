// Package storage — Storage Adapter LINORIAN: абстракция над местом, где
// лежат оригиналы медиафайлов.
//
// В MVP файлы хранятся на локальном томе (Local), позже появится
// S3-совместимая реализация; доменный код работает только с интерфейсом
// Storage и не знает, где физически лежит файл. Ключ объекта — относительный
// путь вида "treeID/sha256[0:2]/sha256.ext", который строит сервис медиа;
// адаптер не придумывает ключи сам.
//
// Local защищён от path traversal: принимает только относительные ключи с
// прямыми слэшами, без "..", абсолютных путей и имён томов Windows. Ключ
// проверяется и нормализуется до обращения к диску, а итоговый путь
// дополнительно сверяется с корнем хранилища.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	// DefaultRoot — корень локального хранилища, если MEDIA_ROOT не задан.
	DefaultRoot = "./media"

	// dirPerm — права на каталоги хранилища: владелец читает и пишет,
	// остальные не имеют доступа.
	dirPerm os.FileMode = 0o750
)

// Ошибки адаптера. ErrNotFound отличает отсутствующий объект от сбоя диска:
// сервис может решить, считать ли это потерей данных.
var (
	// ErrNotFound — объекта с таким ключом в хранилище нет.
	ErrNotFound = errors.New("storage: объект не найден")
	// ErrInvalidKey — ключ не является безопасным относительным путём.
	ErrInvalidKey = errors.New("storage: некорректный ключ")
)

// Storage — место хранения оригиналов медиафайлов. Реализации обязаны
// принимать только относительные ключи, построенные сервисом, и не выходить
// за пределы своего корня.
type Storage interface {
	// Put записывает объект по ключу, заменяя существующий. Чтение из r
	// идёт до EOF; ошибка чтения отменяет запись.
	Put(ctx context.Context, key string, r io.Reader) error
	// Open открывает объект на чтение. Закрывать поток обязан вызывающий.
	// Отсутствующий объект — ErrNotFound.
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	// Delete удаляет объект. Удаление отсутствующего объекта не ошибка:
	// операция идемпотентна.
	Delete(ctx context.Context, key string) error
}

// Local — хранилище в каталоге файловой системы.
type Local struct {
	root string
}

// проверка на этапе компиляции: Local реализует Storage.
var _ Storage = (*Local)(nil)

// NewLocal создаёт локальное хранилище с корнем root и создаёт каталог, если
// его нет: сервис должен получить готовое хранилище при старте, а не при
// первой загрузке. Пустой root отклоняется — молча писать в текущий каталог
// опаснее, чем упасть на конфигурации.
func NewLocal(root string) (*Local, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("storage: пустой корень локального хранилища")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("storage: определить корень %q: %w", root, err)
	}
	if err := os.MkdirAll(abs, dirPerm); err != nil {
		return nil, fmt.Errorf("storage: создать корень %q: %w", abs, err)
	}
	return &Local{root: abs}, nil
}

// FromEnv создаёт локальное хранилище по переменной MEDIA_ROOT; если она не
// задана, используется DefaultRoot. Так старт API следует спецификации
// EP-007: каталог создаётся при сборке хранилища.
func FromEnv() (*Local, error) {
	root := strings.TrimSpace(os.Getenv("MEDIA_ROOT"))
	if root == "" {
		root = DefaultRoot
	}
	return NewLocal(root)
}

// Root возвращает абсолютный путь корня. Нужен для диагностики и тестов;
// доменный код не должен строить пути в обход ключей.
func (l *Local) Root() string { return l.root }

// Put записывает объект через временный файл в том же каталоге и переименование:
// читатель не увидит наполовину записанный файл. На Windows переименование
// поверх существующего файла не поддерживается, поэтому старый объект
// удаляется и переименование повторяется.
func (l *Local) Put(ctx context.Context, key string, r io.Reader) error {
	if r == nil {
		return fmt.Errorf("storage: запись %q без источника данных", key)
	}
	full, err := l.resolve(key)
	if err != nil {
		return err
	}
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return fmt.Errorf("storage: создать каталог объекта %q: %w", key, err)
	}

	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return fmt.Errorf("storage: временный файл для %q: %w", key, err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := io.Copy(tmp, &contextReader{ctx: ctx, r: r}); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("storage: записать объект %q: %w", key, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("storage: закрыть объект %q: %w", key, err)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("storage: запись %q отменена: %w", key, err)
	}

	if err := renameOver(tmpName, full); err != nil {
		return fmt.Errorf("storage: сохранить объект %q: %w", key, err)
	}
	return nil
}

// Open открывает объект на чтение. Отсутствующий объект — ErrNotFound.
func (l *Local) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("storage: открытие %q отменено: %w", key, err)
	}
	full, err := l.resolve(key)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %q", ErrNotFound, key)
	}
	if err != nil {
		return nil, fmt.Errorf("storage: открыть объект %q: %w", key, err)
	}
	return file, nil
}

// Delete удаляет объект. Отсутствующий объект не считается ошибкой.
func (l *Local) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("storage: удаление %q отменено: %w", key, err)
	}
	full, err := l.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("storage: удалить объект %q: %w", key, err)
	}
	return nil
}

// resolve проверяет ключ и превращает его в абсолютный путь внутри корня.
// Двойная проверка — нормализация ключа и сверка относительного пути с
// корнем — нужна, чтобы ошибка в одном правиле не открыла выход из каталога.
func (l *Local) resolve(key string) (string, error) {
	clean, err := cleanKey(key)
	if err != nil {
		return "", err
	}
	full := filepath.Join(l.root, filepath.FromSlash(clean))
	rel, err := filepath.Rel(l.root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: %q выходит за пределы хранилища", ErrInvalidKey, key)
	}
	return full, nil
}

// cleanKey проверяет, что ключ — безопасный относительный путь. Разрешены
// только прямые слэши: обратный слэш на Windows тоже разделитель, и принимать
// его значило бы иметь две разные формы одного ключа.
func cleanKey(key string) (string, error) {
	switch {
	case key == "":
		return "", fmt.Errorf("%w: пустой ключ", ErrInvalidKey)
	case strings.ContainsRune(key, 0):
		return "", fmt.Errorf("%w: ключ содержит нулевой байт", ErrInvalidKey)
	case strings.ContainsRune(key, '\\'):
		return "", fmt.Errorf("%w: %q содержит обратный слэш", ErrInvalidKey, key)
	case path.IsAbs(key), filepath.IsAbs(key):
		return "", fmt.Errorf("%w: %q — абсолютный путь", ErrInvalidKey, key)
	case filepath.VolumeName(key) != "":
		return "", fmt.Errorf("%w: %q содержит имя тома", ErrInvalidKey, key)
	}

	clean := path.Clean(key)
	if clean != key || clean == "." {
		return "", fmt.Errorf("%w: %q не является нормализованным относительным путём", ErrInvalidKey, key)
	}
	for _, part := range strings.Split(clean, "/") {
		if part == ".." {
			return "", fmt.Errorf("%w: %q содержит переход вверх", ErrInvalidKey, key)
		}
	}
	return clean, nil
}

// renameOver переименовывает временный файл в целевой. Если на платформе
// переименование поверх существующего файла невозможно (Windows), старый
// объект удаляется и попытка повторяется.
func renameOver(from, to string) error {
	err := os.Rename(from, to)
	if err == nil {
		return nil
	}
	if _, statErr := os.Stat(to); statErr != nil {
		return err
	}
	if removeErr := os.Remove(to); removeErr != nil {
		return err
	}
	return os.Rename(from, to)
}

// contextReader проверяет отмену контекста перед каждым чтением: долгая
// запись не должна продолжаться после отмены запроса.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
