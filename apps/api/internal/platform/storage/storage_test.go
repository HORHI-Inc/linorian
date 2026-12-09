package storage_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/storage"
)

// readAll открывает объект и читает его целиком.
func readAll(t *testing.T, store storage.Storage, key string) []byte {
	t.Helper()
	rc, err := store.Open(context.Background(), key)
	if err != nil {
		t.Fatalf("Open(%q): %v", key, err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("чтение %q: %v", key, err)
	}
	return data
}

func TestNewLocalCreatesRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "вложенный", "media")
	store, err := storage.NewLocal(root)
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}
	if store.Root() != root {
		t.Fatalf("Root() = %q, хотим %q", store.Root(), root)
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatalf("корень не создан: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("корень %q — не каталог", root)
	}

	if _, err := storage.NewLocal("   "); err == nil {
		t.Fatal("NewLocal с пустым корнем не вернул ошибку")
	}
}

func TestFromEnvDefaultAndOverride(t *testing.T) {
	t.Run("MEDIA_ROOT задан", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "media")
		t.Setenv("MEDIA_ROOT", root)
		store, err := storage.FromEnv()
		if err != nil {
			t.Fatalf("FromEnv: %v", err)
		}
		if store.Root() != root {
			t.Fatalf("Root() = %q, хотим %q", store.Root(), root)
		}
	})

	t.Run("MEDIA_ROOT не задан — ./media", func(t *testing.T) {
		t.Setenv("MEDIA_ROOT", "")
		dir := t.TempDir()
		t.Chdir(dir)
		store, err := storage.FromEnv()
		if err != nil {
			t.Fatalf("FromEnv: %v", err)
		}
		want := filepath.Join(dir, "media")
		if store.Root() != want {
			t.Fatalf("Root() = %q, хотим %q", store.Root(), want)
		}
	})
}

func TestPutOpenDelete(t *testing.T) {
	ctx := context.Background()
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}
	key := "tree/ab/abcdef.png"
	want := []byte("содержимое оригинала")

	if err := store.Put(ctx, key, bytes.NewReader(want)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := readAll(t, store, key); !bytes.Equal(got, want) {
		t.Fatalf("Open вернул %q, хотим %q", got, want)
	}

	// Повторная запись заменяет объект целиком.
	replacement := []byte("новая версия")
	if err := store.Put(ctx, key, bytes.NewReader(replacement)); err != nil {
		t.Fatalf("повторный Put: %v", err)
	}
	if got := readAll(t, store, key); !bytes.Equal(got, replacement) {
		t.Fatalf("после замены Open вернул %q, хотим %q", got, replacement)
	}

	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Open(ctx, key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Open удалённого = %v, хотим ErrNotFound", err)
	}
	// Удаление отсутствующего объекта идемпотентно.
	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("повторный Delete: %v", err)
	}
}

func TestPutEmptyAndCanceled(t *testing.T) {
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}
	if err := store.Put(context.Background(), "a/b", bytes.NewReader(nil)); err != nil {
		t.Fatalf("Put пустого объекта: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := store.Put(ctx, "a/c", strings.NewReader("данные")); err == nil {
		t.Fatal("Put с отменённым контекстом не вернул ошибку")
	}
}

// TestPathTraversal проверяет, что адаптер не выпускает запись за корень и не
// принимает ключи, которые на Windows или Unix означают абсолютный путь.
func TestPathTraversal(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	store, err := storage.NewLocal(root)
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}

	badKeys := []string{
		"",
		".",
		"..",
		"../escape.txt",
		"a/../../escape.txt",
		"a/../b",
		"./a",
		"a/./b",
		"a//b",
		"a/",
		"/absolute.txt",
		`..\escape.txt`,
		`a\b`,
		`C:\escape.txt`,
		"C:/escape.txt",
		"C:escape.txt",
		"a\x00b",
	}

	for _, key := range badKeys {
		t.Run(strings.ReplaceAll(key, "/", "_"), func(t *testing.T) {
			ctx := context.Background()
			err := store.Put(ctx, key, strings.NewReader("вредоносные данные"))
			if !errors.Is(err, storage.ErrInvalidKey) {
				t.Fatalf("Put(%q) = %v, хотим ErrInvalidKey", key, err)
			}
			if _, err := store.Open(ctx, key); !errors.Is(err, storage.ErrInvalidKey) {
				t.Fatalf("Open(%q) = %v, хотим ErrInvalidKey", key, err)
			}
			if err := store.Delete(ctx, key); !errors.Is(err, storage.ErrInvalidKey) {
				t.Fatalf("Delete(%q) = %v, хотим ErrInvalidKey", key, err)
			}
		})
	}

	// За пределы корня ничего не записано.
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatalf("прочитать каталог: %v", err)
	}
	for _, entry := range entries {
		if entry.Name() != "root" {
			t.Fatalf("за пределами корня появился %q", entry.Name())
		}
	}
}

// TestKeyWithNestedDirectories проверяет штатный формат ключа сервиса медиа.
func TestKeyWithNestedDirectories(t *testing.T) {
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}
	key := "6f9619ff-8b86-d011-b42d-00c04fc964ff/ab/abcdef0123456789.pdf"
	if err := store.Put(context.Background(), key, strings.NewReader("%PDF-1.4")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := string(readAll(t, store, key)); got != "%PDF-1.4" {
		t.Fatalf("Open = %q", got)
	}
}
