// Package identity — учётные записи и сессии LINORIAN.
//
// Пароли хранятся только argon2id-хэшем, токен сессии существует в открытом
// виде лишь у клиента: в базе лежит его SHA-256. Пакет не читает переменные
// окружения — всё, что зависит от окружения (флаг Secure у cookie), приходит
// аргументом.
package identity

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Параметры argon2id. 64 МиБ памяти, 3 итерации и 2 потока — компромисс между
// стойкостью к перебору и временем ответа на слабом сервере (спек EP-004 §3.3).
// Формат хранения фиксирован:
//
//	argon2id$v=19$m=65536,t=3,p=2$<base64(salt)>$<base64(hash)>
const (
	argonMemoryKiB = 65536 // 64 МиБ
	argonTime      = 3
	argonThreads   = 2
	argonKeyLen    = 32
	argonSaltLen   = 16
)

// Границы для хэшей, которые приходят из базы. Свои параметры всегда
// argonMemoryKiB/argonTime/argonThreads, но проверка читает их из строки, чтобы
// смена параметров не ломала вход старыми учётными записями. Границы защищают
// от подсунутого хэша с m=1 ТиБ: такой вызов съел бы память процесса.
const (
	minArgonMemoryKiB = 8 * 1024
	maxArgonMemoryKiB = 256 * 1024
	minArgonTime      = 1
	maxArgonTime      = 16
	maxArgonThreads   = 32
	minArgonKeyLen    = 16
	maxArgonKeyLen    = 64
	minArgonSaltLen   = 8
	maxArgonSaltLen   = 64
)

// errInvalidHash — хэш не в формате argon2id. Наружу не отдаётся: для клиента
// это неотличимо от неверного пароля.
var errInvalidHash = errors.New("identity: некорректный хэш пароля")

// HashPassword возвращает argon2id-хэш пароля в формате хранения. Соль
// случайная, 16 байт, поэтому один и тот же пароль даёт разные хэши.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("identity: соль пароля: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
	return encodeHash(salt, key), nil
}

// VerifyPassword проверяет пароль против хэша в формате хранения. Второе
// значение — ошибка разбора хэша: неверный пароль ею не является, это (false,
// nil). Пустой пароль проверяется как любой другой; запрет на короткие пароли
// — забота Register.
func VerifyPassword(password, encoded string) (bool, error) {
	memory, timeCost, threads, salt, want, err := decodeHash(encoded)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, timeCost, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// encodeHash собирает строку хранения. base64 без padding: '+' и '/' в cookie
// и в логах не нужны, а '=' пришлось бы экранировать.
func encodeHash(salt, key []byte) string {
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemoryKiB, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(key))
}

// decodeHash разбирает строку хранения и проверяет границы параметров.
func decodeHash(encoded string) (memory, timeCost uint32, threads uint8, salt, key []byte, err error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "argon2id" {
		return 0, 0, 0, nil, nil, errInvalidHash
	}
	if parts[1] != "v="+strconv.Itoa(argon2.Version) {
		return 0, 0, 0, nil, nil, errInvalidHash
	}
	if memory, timeCost, threads, err = parseParams(parts[2]); err != nil {
		return 0, 0, 0, nil, nil, err
	}

	b64 := base64.RawStdEncoding
	if salt, err = b64.DecodeString(parts[3]); err != nil {
		return 0, 0, 0, nil, nil, errInvalidHash
	}
	if key, err = b64.DecodeString(parts[4]); err != nil {
		return 0, 0, 0, nil, nil, errInvalidHash
	}
	if len(salt) < minArgonSaltLen || len(salt) > maxArgonSaltLen ||
		len(key) < minArgonKeyLen || len(key) > maxArgonKeyLen {
		return 0, 0, 0, nil, nil, errInvalidHash
	}
	return memory, timeCost, threads, salt, key, nil
}

// parseParams разбирает "m=65536,t=3,p=2" строго в этом порядке.
func parseParams(raw string) (memory, timeCost uint32, threads uint8, err error) {
	fields := strings.Split(raw, ",")
	if len(fields) != 3 {
		return 0, 0, 0, errInvalidHash
	}
	m, err := parseParam(fields[0], "m", 32)
	if err != nil {
		return 0, 0, 0, errInvalidHash
	}
	t, err := parseParam(fields[1], "t", 32)
	if err != nil {
		return 0, 0, 0, errInvalidHash
	}
	p, err := parseParam(fields[2], "p", 8)
	if err != nil {
		return 0, 0, 0, errInvalidHash
	}
	if m < minArgonMemoryKiB || m > maxArgonMemoryKiB ||
		t < minArgonTime || t > maxArgonTime ||
		p < 1 || p > maxArgonThreads {
		return 0, 0, 0, errInvalidHash
	}
	return uint32(m), uint32(t), uint8(p), nil
}

// parseParam разбирает "ключ=значение" с указанной разрядностью значения.
func parseParam(raw, key string, bits int) (uint64, error) {
	value, ok := strings.CutPrefix(raw, key+"=")
	if !ok || value == "" {
		return 0, errInvalidHash
	}
	return strconv.ParseUint(value, 10, bits)
}
