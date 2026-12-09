package media

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Образцы первых байт файлов: MIME определяется по содержимому, а не по
// расширению, поэтому тест фиксирует именно сигнатуры.
var mimeSamples = []struct {
	name  string
	head  []byte
	mime  string
	kind  string
	ext   string
	valid bool
}{
	{"PNG", []byte("\x89PNG\r\n\x1a\n"), "image/png", "photo", ".png", true},
	{"JPEG", []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00"), "image/jpeg", "photo", ".jpg", true},
	{"GIF", []byte("GIF89a\x01\x00\x01\x00"), "image/gif", "photo", ".gif", true},
	{"WEBP", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), "image/webp", "photo", ".webp", true},
	{"PDF", []byte("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"), "application/pdf", "document", ".pdf", true},
	{"MP3", []byte("ID3\x04\x00\x00\x00\x00\x00\x00"), "audio/mpeg", "audio", ".mp3", true},
	{"WAV", []byte("RIFF\x00\x00\x00\x00WAVEfmt "), "audio/wave", "audio", ".wav", true},
	{"MP4", []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom<\x06t\xbfmdat"), "video/mp4", "video", ".mp4", true},
	{"WEBM", []byte("\x1a\x45\xdf\xa3\x01\x00\x00\x00"), "video/webm", "video", ".webm", true},
	{"TEXT", []byte("обычный текст"), "text/plain", "", "", false},
	{"EMPTY", nil, "text/plain", "", "", false},
	{"OCTET", []byte{0x00, 0x01, 0x02, 0x03}, "application/octet-stream", "", "", false},
}

func TestDetectMime(t *testing.T) {
	for _, sample := range mimeSamples {
		t.Run(sample.name, func(t *testing.T) {
			got, err := detectMime(sample.head)
			if !sample.valid {
				if !errors.Is(err, ErrValidation) {
					t.Fatalf("detectMime(%q) = %q, %v; хотим ErrValidation", sample.name, got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("detectMime: %v", err)
			}
			if got != sample.mime {
				t.Fatalf("MIME = %q, хотим %q", got, sample.mime)
			}
			if kind := kindForMime(got); kind != sample.kind {
				t.Fatalf("kind = %q, хотим %q", kind, sample.kind)
			}
			if ext := extensionFor(got); ext != sample.ext {
				t.Fatalf("extension = %q, хотим %q", ext, sample.ext)
			}
		})
	}
}

func TestStorageKeyFormat(t *testing.T) {
	treeID := uuid.MustParse("6f9619ff-8b86-d011-b42d-00c04fc964ff")
	sum := strings.Repeat("ab", 32)
	key := storageKey(treeID, sum, ".pdf")
	want := "6f9619ff-8b86-d011-b42d-00c04fc964ff/ab/" + sum + ".pdf"
	if key != want {
		t.Fatalf("storageKey = %q, хотим %q", key, want)
	}
}

func TestResolveKind(t *testing.T) {
	if kind, err := resolveKind("", "image/png"); err != nil || kind != "photo" {
		t.Fatalf("resolveKind пустого = %q, %v", kind, err)
	}
	if kind, err := resolveKind("document", "image/png"); err != nil || kind != "document" {
		t.Fatalf("resolveKind явного = %q, %v", kind, err)
	}
	// «scan» не входит в набор media_object.kind.
	if _, err := resolveKind("scan", "image/png"); !errors.Is(err, ErrValidation) {
		t.Fatalf("resolveKind неизвестного = %v, хотим ErrValidation", err)
	}
}

func TestSanitizeOriginalName(t *testing.T) {
	tests := map[string]string{
		"photo.png":                     "photo.png",
		`C:\Users\family\photo.png`:     "photo.png",
		"/home/family/archive/scan.pdf": "scan.pdf",
		"../../etc/passwd":              "passwd",
		"   ":                           "",
		"..":                            "",
	}
	for raw, want := range tests {
		if got := sanitizeOriginalName(raw); got != want {
			t.Fatalf("sanitizeOriginalName(%q) = %q, хотим %q", raw, got, want)
		}
	}
}

func TestValidateLinkInput(t *testing.T) {
	target := uuid.New()
	link, err := validateLinkInput(LinkInput{TargetType: "person", TargetID: target})
	if err != nil {
		t.Fatalf("validateLinkInput: %v", err)
	}
	if link.Role != "other" {
		t.Fatalf("роль по умолчанию = %q, хотим other", link.Role)
	}
	if _, err := validateLinkInput(LinkInput{TargetType: "person", TargetID: target, Position: -1}); !errors.Is(err, ErrValidation) {
		t.Fatalf("отрицательная позиция = %v, хотим ErrValidation", err)
	}
	if kind, err := validateKind(""); err != nil || kind != defaultKind {
		t.Fatalf("validateKind пустого = %q, %v", kind, err)
	}
}
