package assertion_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/assertion"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

var errUnexpectedCall = errors.New("fake: неожиданный вызов сервиса")

// fakeService реализует assertion.ServiceAPI; незаданный метод считается
// ошибкой.
type fakeService struct {
	createFn         func(ctx context.Context, actorID, treeID uuid.UUID, in assertion.Input) (assertion.Assertion, error)
	getFn            func(ctx context.Context, userID, assertionID uuid.UUID) (assertion.Assertion, error)
	listFn           func(ctx context.Context, userID, treeID uuid.UUID, subjectType string, subjectID uuid.UUID) ([]assertion.Assertion, error)
	updateFn         func(ctx context.Context, actorID, assertionID uuid.UUID, in assertion.UpdateInput) (assertion.Assertion, error)
	deleteFn         func(ctx context.Context, actorID, assertionID uuid.UUID) error
	evidenceFn       func(ctx context.Context, userID, assertionID uuid.UUID) ([]assertion.Evidence, error)
	addEvidenceFn    func(ctx context.Context, actorID, assertionID, citationID uuid.UUID, direction, note string) (assertion.Evidence, error)
	removeEvidenceFn func(ctx context.Context, actorID, assertionID, citationID uuid.UUID, direction string) error
}

func (f *fakeService) Create(ctx context.Context, actorID, treeID uuid.UUID, in assertion.Input) (assertion.Assertion, error) {
	if f.createFn != nil {
		return f.createFn(ctx, actorID, treeID, in)
	}
	return assertion.Assertion{}, errUnexpectedCall
}

func (f *fakeService) Get(ctx context.Context, userID, assertionID uuid.UUID) (assertion.Assertion, error) {
	if f.getFn != nil {
		return f.getFn(ctx, userID, assertionID)
	}
	return assertion.Assertion{}, errUnexpectedCall
}

func (f *fakeService) List(ctx context.Context, userID, treeID uuid.UUID, subjectType string, subjectID uuid.UUID) ([]assertion.Assertion, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID, treeID, subjectType, subjectID)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) Update(ctx context.Context, actorID, assertionID uuid.UUID, in assertion.UpdateInput) (assertion.Assertion, error) {
	if f.updateFn != nil {
		return f.updateFn(ctx, actorID, assertionID, in)
	}
	return assertion.Assertion{}, errUnexpectedCall
}

func (f *fakeService) Delete(ctx context.Context, actorID, assertionID uuid.UUID) error {
	if f.deleteFn != nil {
		return f.deleteFn(ctx, actorID, assertionID)
	}
	return errUnexpectedCall
}

func (f *fakeService) Evidence(ctx context.Context, userID, assertionID uuid.UUID) ([]assertion.Evidence, error) {
	if f.evidenceFn != nil {
		return f.evidenceFn(ctx, userID, assertionID)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) AddEvidence(ctx context.Context, actorID, assertionID, citationID uuid.UUID, direction, note string) (assertion.Evidence, error) {
	if f.addEvidenceFn != nil {
		return f.addEvidenceFn(ctx, actorID, assertionID, citationID, direction, note)
	}
	return assertion.Evidence{}, errUnexpectedCall
}

func (f *fakeService) RemoveEvidence(ctx context.Context, actorID, assertionID, citationID uuid.UUID, direction string) error {
	if f.removeEvidenceFn != nil {
		return f.removeEvidenceFn(ctx, actorID, assertionID, citationID, direction)
	}
	return errUnexpectedCall
}

func newHandler(service assertion.ServiceAPI) http.Handler {
	mux := http.NewServeMux()
	assertion.NewHandler(service).Register(mux, "/api/v1")
	return mux
}

func doRequest(t *testing.T, handler http.Handler, method, path, body string, userID uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if userID != uuid.Nil {
		req = req.WithContext(authz.WithUserID(req.Context(), userID))
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) httpx.ErrorResponse {
	t.Helper()
	var body httpx.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v; тело: %q", err, rec.Body.String())
	}
	return body
}

// sampleAssertion — утверждение для ответов фейкового сервиса.
func sampleAssertion(treeID uuid.UUID) assertion.Assertion {
	author := uuid.New()
	return assertion.Assertion{
		ID:           uuid.New(),
		TreeID:       treeID,
		SubjectType:  assertion.SubjectPerson,
		SubjectID:    uuid.New(),
		Predicate:    "birth",
		Value:        json.RawMessage(`{"date":"1900"}`),
		DisplayText:  "1900",
		Status:       assertion.StatusProbable,
		AuthorUserID: &author,
		Version:      1,
	}
}

func TestHandlerRequiresAuth(t *testing.T) {
	treeID := uuid.New()
	assertionID := uuid.New()
	citationID := uuid.New()

	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"список утверждений", http.MethodGet, "/api/v1/trees/" + treeID.String() + "/assertions", ""},
		{"создание утверждения", http.MethodPost, "/api/v1/trees/" + treeID.String() + "/assertions", `{}`},
		{"чтение утверждения", http.MethodGet, "/api/v1/assertions/" + assertionID.String(), ""},
		{"правка утверждения", http.MethodPatch, "/api/v1/assertions/" + assertionID.String(), `{}`},
		{"удаление утверждения", http.MethodDelete, "/api/v1/assertions/" + assertionID.String(), ""},
		{"список доказательств", http.MethodGet, "/api/v1/assertions/" + assertionID.String() + "/evidence", ""},
		{"добавление доказательства", http.MethodPost,
			"/api/v1/assertions/" + assertionID.String() + "/evidence", `{}`},
		{"удаление доказательства", http.MethodDelete,
			"/api/v1/assertions/" + assertionID.String() + "/evidence/" + citationID.String() + "?direction=supports", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, newHandler(&fakeService{}), tt.method, tt.path, tt.body, uuid.Nil)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("статус: получили %d, хотим 401; тело: %s", rec.Code, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != "unauthorized" {
				t.Errorf("код ошибки: получили %q, хотим unauthorized", got)
			}
		})
	}
}

func TestHandlerCreateAssertion(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	assertionID := uuid.New()
	subjectID := uuid.New()
	var gotInput assertion.Input

	fake := &fakeService{
		createFn: func(_ context.Context, actorID, gotTreeID uuid.UUID, in assertion.Input) (assertion.Assertion, error) {
			if actorID != userID || gotTreeID != treeID {
				t.Errorf("получили actor=%v tree=%v, хотим %v %v", actorID, gotTreeID, userID, treeID)
			}
			gotInput = in
			return assertion.Assertion{
				ID:          assertionID,
				TreeID:      treeID,
				SubjectType: in.SubjectType,
				SubjectID:   in.SubjectID,
				Predicate:   in.Predicate,
				Value:       in.Value,
				DisplayText: in.DisplayText,
				Status:      in.Status,
				Version:     1,
			}, nil
		},
	}

	body := `{"subjectType":"person","subjectId":"` + subjectID.String() +
		`","predicate":"birth","value":{"date":"1900","place":"Москва"},` +
		`"displayText":"1900, Москва","status":"probable"}`
	rec := doRequest(t, newHandler(fake), http.MethodPost,
		"/api/v1/trees/"+treeID.String()+"/assertions", body, userID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}

	if gotInput.SubjectType != assertion.SubjectPerson || gotInput.SubjectID != subjectID ||
		gotInput.Predicate != "birth" || gotInput.DisplayText != "1900, Москва" ||
		gotInput.Status != assertion.StatusProbable {
		t.Errorf("вход утверждения: получили %+v", gotInput)
	}
	var value map[string]string
	if err := json.Unmarshal(gotInput.Value, &value); err != nil {
		t.Fatalf("value не JSON-объект: %v", err)
	}
	if value["place"] != "Москва" {
		t.Errorf("value.place: получили %q", value["place"])
	}

	var resp struct {
		Assertion struct {
			ID          uuid.UUID `json:"id"`
			TreeID      uuid.UUID `json:"treeId"`
			SubjectType string    `json:"subjectType"`
			Status      string    `json:"status"`
			Version     int64     `json:"version"`
		} `json:"assertion"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if resp.Assertion.ID != assertionID || resp.Assertion.TreeID != treeID ||
		resp.Assertion.SubjectType != "person" || resp.Assertion.Status != "probable" ||
		resp.Assertion.Version != 1 {
		t.Errorf("ответ: получили %+v", resp.Assertion)
	}
}

func TestHandlerListAssertions(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	subjectID := uuid.New()

	t.Run("фильтр по субъекту", func(t *testing.T) {
		fake := &fakeService{
			listFn: func(_ context.Context, gotUserID, gotTreeID uuid.UUID, subjectType string, gotSubjectID uuid.UUID) ([]assertion.Assertion, error) {
				if gotUserID != userID || gotTreeID != treeID ||
					subjectType != assertion.SubjectPerson || gotSubjectID != subjectID {
					t.Errorf("получили user=%v tree=%v type=%q subject=%v",
						gotUserID, gotTreeID, subjectType, gotSubjectID)
				}
				return []assertion.Assertion{
					sampleAssertion(treeID),
					{ID: uuid.New(), TreeID: treeID, SubjectType: assertion.SubjectPerson,
						SubjectID: subjectID, Predicate: "name", Value: json.RawMessage(`{"text":"Иван"}`),
						Status: assertion.StatusUnverified, Version: 1},
				}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/trees/"+treeID.String()+"/assertions?subjectType=person&subjectId="+subjectID.String(),
			"", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Assertions []struct {
				ID     uuid.UUID `json:"id"`
				Status string    `json:"status"`
			} `json:"assertions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if len(body.Assertions) != 2 {
			t.Fatalf("утверждений: получили %d, хотим 2", len(body.Assertions))
		}
		if body.Assertions[0].Status != assertion.StatusProbable {
			t.Errorf("статус первого: получили %q", body.Assertions[0].Status)
		}
	})

	t.Run("пустой список — пустой массив", func(t *testing.T) {
		fake := &fakeService{
			listFn: func(context.Context, uuid.UUID, uuid.UUID, string, uuid.UUID) ([]assertion.Assertion, error) {
				return []assertion.Assertion{}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/trees/"+treeID.String()+"/assertions", "", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200", rec.Code)
		}
		var body struct {
			Assertions []json.RawMessage `json:"assertions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if body.Assertions == nil {
			t.Errorf("assertions должен быть [], получили null: %s", rec.Body.String())
		}
	})
}

func TestHandlerGetAssertion(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	item := sampleAssertion(treeID)
	citationID := uuid.New()

	fake := &fakeService{
		getFn: func(_ context.Context, gotUserID, gotAssertionID uuid.UUID) (assertion.Assertion, error) {
			if gotUserID != userID || gotAssertionID != item.ID {
				t.Errorf("получили user=%v assertion=%v", gotUserID, gotAssertionID)
			}
			return item, nil
		},
		evidenceFn: func(_ context.Context, gotUserID, gotAssertionID uuid.UUID) ([]assertion.Evidence, error) {
			if gotUserID != userID || gotAssertionID != item.ID {
				t.Errorf("доказательства: user=%v assertion=%v", gotUserID, gotAssertionID)
			}
			return []assertion.Evidence{{
				AssertionID: item.ID,
				CitationID:  citationID,
				Direction:   assertion.DirectionSupports,
				Note:        "метрика",
			}}, nil
		},
	}

	rec := doRequest(t, newHandler(fake), http.MethodGet,
		"/api/v1/assertions/"+item.ID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Assertion struct {
			ID          uuid.UUID       `json:"id"`
			SubjectType string          `json:"subjectType"`
			Value       json.RawMessage `json:"value"`
			Version     int64           `json:"version"`
		} `json:"assertion"`
		Evidence []struct {
			CitationID uuid.UUID `json:"citationId"`
			Direction  string    `json:"direction"`
			Note       string    `json:"note"`
		} `json:"evidence"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.Assertion.ID != item.ID || body.Assertion.SubjectType != "person" ||
		body.Assertion.Version != 1 {
		t.Errorf("утверждение в ответе: получили %+v", body.Assertion)
	}
	if len(body.Evidence) != 1 || body.Evidence[0].CitationID != citationID ||
		body.Evidence[0].Direction != assertion.DirectionSupports ||
		body.Evidence[0].Note != "метрика" {
		t.Errorf("доказательства в ответе: получили %+v", body.Evidence)
	}
}

func TestHandlerUpdateAssertion(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	item := sampleAssertion(treeID)
	var gotInput assertion.UpdateInput

	fake := &fakeService{
		updateFn: func(_ context.Context, actorID, assertionID uuid.UUID, in assertion.UpdateInput) (assertion.Assertion, error) {
			if actorID != userID || assertionID != item.ID {
				t.Errorf("получили actor=%v assertion=%v", actorID, assertionID)
			}
			gotInput = in
			updated := item
			updated.Predicate = in.Predicate
			updated.Value = in.Value
			updated.DisplayText = in.DisplayText
			updated.Status = in.Status
			updated.Version = item.Version + 1
			return updated, nil
		},
	}

	body := `{"predicate":"death","value":{"date":"1950"},"displayText":"1950",` +
		`"status":"confirmed","version":1}`
	rec := doRequest(t, newHandler(fake), http.MethodPatch,
		"/api/v1/assertions/"+item.ID.String(), body, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.Predicate != "death" || gotInput.Status != assertion.StatusConfirmed ||
		gotInput.Version != 1 || gotInput.DisplayText != "1950" {
		t.Errorf("вход правки: получили %+v", gotInput)
	}
	var resp struct {
		Assertion struct {
			Version int64  `json:"version"`
			Status  string `json:"status"`
		} `json:"assertion"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if resp.Assertion.Version != 2 || resp.Assertion.Status != "confirmed" {
		t.Errorf("ответ правки: получили %+v", resp.Assertion)
	}
}

func TestHandlerDeleteAssertion(t *testing.T) {
	userID := uuid.New()
	assertionID := uuid.New()
	var gotID uuid.UUID

	fake := &fakeService{
		deleteFn: func(_ context.Context, actorID, id uuid.UUID) error {
			if actorID != userID {
				t.Errorf("actor = %v, хотим %v", actorID, userID)
			}
			gotID = id
			return nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodDelete, "/api/v1/assertions/"+assertionID.String(), "", userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if gotID != assertionID {
		t.Errorf("удаляемое утверждение: получили %v, хотим %v", gotID, assertionID)
	}
}

func TestHandlerEvidence(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	item := sampleAssertion(treeID)
	citationID := uuid.New()

	t.Run("список доказательств", func(t *testing.T) {
		fake := &fakeService{
			evidenceFn: func(_ context.Context, gotUserID, gotAssertionID uuid.UUID) ([]assertion.Evidence, error) {
				if gotUserID != userID || gotAssertionID != item.ID {
					t.Errorf("получили user=%v assertion=%v", gotUserID, gotAssertionID)
				}
				return []assertion.Evidence{
					{AssertionID: item.ID, CitationID: citationID, Direction: assertion.DirectionSupports},
					{AssertionID: item.ID, CitationID: uuid.New(), Direction: assertion.DirectionRefutes},
				}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/assertions/"+item.ID.String()+"/evidence", "", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Evidence []struct {
				Direction string `json:"direction"`
			} `json:"evidence"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if len(body.Evidence) != 2 || body.Evidence[0].Direction != "supports" ||
			body.Evidence[1].Direction != "refutes" {
			t.Errorf("доказательства: получили %+v", body.Evidence)
		}
	})

	t.Run("добавление доказательства", func(t *testing.T) {
		var gotCitation uuid.UUID
		var gotDirection, gotNote string
		fake := &fakeService{
			addEvidenceFn: func(_ context.Context, actorID, assertionID, citation uuid.UUID, direction, note string) (assertion.Evidence, error) {
				if actorID != userID || assertionID != item.ID {
					t.Errorf("получили actor=%v assertion=%v", actorID, assertionID)
				}
				gotCitation, gotDirection, gotNote = citation, direction, note
				return assertion.Evidence{
					AssertionID: item.ID, CitationID: citation, Direction: direction, Note: note,
				}, nil
			},
		}
		body := `{"citationId":"` + citationID.String() + `","direction":"refutes","note":"метрика"}`
		rec := doRequest(t, newHandler(fake), http.MethodPost,
			"/api/v1/assertions/"+item.ID.String()+"/evidence", body, userID)
		if rec.Code != http.StatusCreated {
			t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
		}
		if gotCitation != citationID || gotDirection != assertion.DirectionRefutes || gotNote != "метрика" {
			t.Errorf("доказательство: получили citation=%v direction=%q note=%q",
				gotCitation, gotDirection, gotNote)
		}
		var resp struct {
			Evidence struct {
				CitationID uuid.UUID `json:"citationId"`
				Direction  string    `json:"direction"`
			} `json:"evidence"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if resp.Evidence.CitationID != citationID || resp.Evidence.Direction != "refutes" {
			t.Errorf("ответ: получили %+v", resp.Evidence)
		}
	})

	t.Run("удаление доказательства по направлению", func(t *testing.T) {
		var gotCitation uuid.UUID
		var gotDirection string
		fake := &fakeService{
			removeEvidenceFn: func(_ context.Context, actorID, assertionID, citation uuid.UUID, direction string) error {
				if actorID != userID || assertionID != item.ID {
					t.Errorf("получили actor=%v assertion=%v", actorID, assertionID)
				}
				gotCitation, gotDirection = citation, direction
				return nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodDelete,
			"/api/v1/assertions/"+item.ID.String()+"/evidence/"+citationID.String()+"?direction=supports",
			"", userID)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
		}
		if gotCitation != citationID || gotDirection != "supports" {
			t.Errorf("удаление: получили citation=%v direction=%q", gotCitation, gotDirection)
		}
	})
}

func TestHandlerBadPathAndBody(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()

	tests := []struct {
		name   string
		method string
		path   string
		body   string
		code   string
	}{
		{"битый treeId", http.MethodGet, "/api/v1/trees/not-a-uuid/assertions", "", "validation_error"},
		{"битый assertionId", http.MethodGet, "/api/v1/assertions/not-a-uuid", "", "validation_error"},
		{"нулевой assertionId", http.MethodGet,
			"/api/v1/assertions/00000000-0000-0000-0000-000000000000", "", "validation_error"},
		{"битый subjectId", http.MethodGet,
			"/api/v1/trees/" + treeID.String() + "/assertions?subjectType=person&subjectId=oops", "", "validation_error"},
		{"тело не JSON", http.MethodPost, "/api/v1/trees/" + treeID.String() + "/assertions", "not json", "validation_error"},
		{"лишние данные в теле", http.MethodPost,
			"/api/v1/trees/" + treeID.String() + "/assertions", `{"a":1}{"b":2}`, "validation_error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, newHandler(&fakeService{}), tt.method, tt.path, tt.body, userID)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("статус: получили %d, хотим 400; тело: %s", rec.Code, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != tt.code {
				t.Errorf("код ошибки: получили %q, хотим %q", got, tt.code)
			}
		})
	}
}

func TestHandlerErrorMapping(t *testing.T) {
	userID := uuid.New()
	assertionID := uuid.New()

	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"валидация", assertion.ErrValidation, http.StatusBadRequest, "validation_error"},
		{"не найдено", assertion.ErrNotFound, http.StatusNotFound, "not_found"},
		{"запрещено", assertion.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"конфликт версий", assertion.ErrVersionConflict, http.StatusConflict, "conflict"},
		{"конфликт", assertion.ErrConflict, http.StatusConflict, "conflict"},
		{"внутренняя", errors.New("сбой базы"), http.StatusInternalServerError, "internal_error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeService{
				getFn: func(context.Context, uuid.UUID, uuid.UUID) (assertion.Assertion, error) {
					return assertion.Assertion{}, tt.err
				},
			}
			rec := doRequest(t, newHandler(fake), http.MethodGet,
				"/api/v1/assertions/"+assertionID.String(), "", userID)
			if rec.Code != tt.status {
				t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, tt.status, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != tt.code {
				t.Errorf("код ошибки: получили %q, хотим %q", got, tt.code)
			}
		})
	}
}

func TestHandlerRegisterTrailingSlash(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()

	mux := http.NewServeMux()
	assertion.NewHandler(&fakeService{
		listFn: func(context.Context, uuid.UUID, uuid.UUID, string, uuid.UUID) ([]assertion.Assertion, error) {
			return []assertion.Assertion{}, nil
		},
	}).Register(mux, "/api/v1/")

	rec := doRequest(t, mux, http.MethodGet, "/api/v1/trees/"+treeID.String()+"/assertions", "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
}
