package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	// SessionCookieName — имя cookie сессии. Зафиксировано контрактом API и
	// описано в OpenAPI (securitySchemes.sessionCookie).
	SessionCookieName = "linorian_session"

	// SessionTTL — срок жизни сессии: 30 дней (спек EP-004 §3.3).
	SessionTTL = 30 * 24 * time.Hour

	// sessionTokenBytes — длина случайного токена до кодирования: 32 байта.
	sessionTokenBytes = 32
)

// NewSessionToken возвращает новый токен сессии: 32 случайных байта в base64url
// без padding (43 символа). Токен видит только клиент; в базе лежит его SHA-256.
func NewSessionToken() (string, error) {
	buf := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("identity: токен сессии: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashSessionToken возвращает SHA-256 токена — ровно то, что хранится в
// session.token_hash. Открытый токен в базу не попадает никогда.
func HashSessionToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// SetSessionCookie пишет cookie сессии. secure включает флаг Secure: его
// выставляет вызывающий код по APP_ENV=prod, сам пакет окружение не читает.
// Cookie сессионная по смыслу, но с явным Expires: браузер не должен держать
// её после истечения срока на сервере.
func SetSessionCookie(w http.ResponseWriter, token string, expires time.Time, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearSessionCookie удаляет cookie сессии: пустое значение, MaxAge=-1 и срок в
// прошлом. secure должен совпадать с тем, что использовался при установке,
// иначе браузер оставит cookie как есть.
func ClearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(1, 0).UTC(),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// SessionTokenFromRequest достаёт токен сессии из cookie запроса. Пустая
// строка — сессии нет: отсутствующая, пустая или испорченная cookie не
// отличаются от её отсутствия.
func SessionTokenFromRequest(r *http.Request) string {
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(cookie.Value)
}
