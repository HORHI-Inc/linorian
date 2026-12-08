package event_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/event"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/dateexpr"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

var errUnexpectedCall = errors.New("fake: неожиданный вызов сервиса")

// fakeService реализует event.ServiceAPI; незаданный метод считается ошибкой.
type fakeService struct {
	createFn            func(ctx context.Context, actorID, treeID uuid.UUID, in event.EventInput, participants []event.ParticipantInput) (event.Event, error)
	getFn               func(ctx context.Context, userID, eventID uuid.UUID) (event.Event, []event.Participant, error)
	listFn              func(ctx context.Context, userID, treeID uuid.UUID, kind string, limit, offset int) ([]event.Event, error)
	updateFn            func(ctx context.Context, actorID, eventID uuid.UUID, in event.EventInput) (event.Event, error)
	deleteFn            func(ctx context.Context, actorID, eventID uuid.UUID) error
	addParticipantFn    func(ctx context.Context, actorID, eventID uuid.UUID, in event.ParticipantInput) (event.Participant, error)
	removeParticipantFn func(ctx context.Context, actorID, eventID, personID uuid.UUID, role string) error
}

func (f *fakeService) Create(ctx context.Context, actorID, treeID uuid.UUID, in event.EventInput, participants []event.ParticipantInput) (event.Event, error) {
	if f.createFn != nil {
		return f.createFn(ctx, actorID, treeID, in, participants)
	}
	return event.Event{}, errUnexpectedCall
}

func (f *fakeService) Get(ctx context.Context, userID, eventID uuid.UUID) (event.Event, []event.Participant, error) {
	if f.getFn != nil {
		return f.getFn(ctx, userID, eventID)
	}
	return event.Event{}, nil, errUnexpectedCall
}

func (f *fakeService) List(ctx context.Context, userID, treeID uuid.UUID, kind string, limit, offset int) ([]event.Event, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID, treeID, kind, limit, offset)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) Update(ctx context.Context, actorID, eventID uuid.UUID, in event.EventInput) (event.Event, error) {
	if f.updateFn != nil {
		return f.updateFn(ctx, actorID, eventID, in)
	}
	return event.Event{}, errUnexpectedCall
}

func (f *fakeService) Delete(ctx context.Context, actorID, eventID uuid.UUID) error {
	if f.deleteFn != nil {
		return f.deleteFn(ctx, actorID, eventID)
	}
	return errUnexpectedCall
}

func (f *fakeService) AddParticipant(ctx context.Context, actorID, eventID uuid.UUID, in event.ParticipantInput) (event.Participant, error) {
	if f.addParticipantFn != nil {
		return f.addParticipantFn(ctx, actorID, eventID, in)
	}
	return event.Participant{}, errUnexpectedCall
}

func (f *fakeService) RemoveParticipant(ctx context.Context, actorID, eventID, personID uuid.UUID, role string) error {
	if f.removeParticipantFn != nil {
		return f.removeParticipantFn(ctx, actorID, eventID, personID, role)
	}
	return errUnexpectedCall
}

func newHandler(service event.ServiceAPI) http.Handler {
	mux := http.NewServeMux()
	event.NewHandler(service).Register(mux, "/api/v1")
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

// sampleEvent — событие с датой для проверки JSON-представления.
func sampleEvent(t *testing.T, treeID uuid.UUID) event.Event {
	t.Helper()
	earliest, _ := time.Parse("2006-01-02", "1904-05-12")
	latest := earliest
	return event.Event{
		ID:          uuid.New(),
		TreeID:      treeID,
		Kind:        event.KindBirth,
		PlaceText:   "Москва",
		Description: "рождение",
		Date: &dateexpr.Expression{
			Raw:       "12 мая 1904",
			Calendar:  dateexpr.CalendarJulian,
			Precision: dateexpr.PrecisionDay,
			Qualifier: dateexpr.QualifierExact,
			Earliest:  &earliest,
			Latest:    &latest,
		},
		Version: 1,
	}
}

func TestHandlerRequiresAuth(t *testing.T) {
	eventID := uuid.New()
	treeID := uuid.New()
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"список", http.MethodGet, "/api/v1/trees/" + treeID.String() + "/events", ""},
		{"создание", http.MethodPost, "/api/v1/trees/" + treeID.String() + "/events", `{"kind":"birth","participants":[]}`},
		{"чтение", http.MethodGet, "/api/v1/events/" + eventID.String(), ""},
		{"правка", http.MethodPatch, "/api/v1/events/" + eventID.String(), `{"kind":"birth"}`},
		{"удаление", http.MethodDelete, "/api/v1/events/" + eventID.String(), ""},
		{"добавление участника", http.MethodPost, "/api/v1/events/" + eventID.String() + "/participants", `{"personId":"` + uuid.NewString() + `","role":"subject"}`},
		{"удаление участника", http.MethodDelete, "/api/v1/events/" + eventID.String() + "/participants?personId=" + uuid.NewString() + "&role=subject", ""},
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

func TestHandlerCreate(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	personID := uuid.New()
	witnessID := uuid.New()
	returned := sampleEvent(t, treeID)

	var (
		gotInput        event.EventInput
		gotParticipants []event.ParticipantInput
	)
	fake := &fakeService{
		createFn: func(_ context.Context, actorID, gotTreeID uuid.UUID, in event.EventInput, participants []event.ParticipantInput) (event.Event, error) {
			if actorID != userID || gotTreeID != treeID {
				t.Errorf("получили actor=%v tree=%v, хотим %v %v", actorID, gotTreeID, userID, treeID)
			}
			gotInput = in
			gotParticipants = participants
			return returned, nil
		},
	}

	body := `{
		"kind":"birth",
		"date":{"raw":"12 мая 1904","calendar":"julian","precision":"day","qualifier":"exact","earliest":"1904-05-12"},
		"placeText":"Москва",
		"description":"рождение",
		"participants":[
			{"personId":"` + personID.String() + `","role":"subject","position":0},
			{"personId":"` + witnessID.String() + `","role":"witness","position":1}
		]
	}`
	rec := doRequest(t, newHandler(fake), http.MethodPost, "/api/v1/trees/"+treeID.String()+"/events", body, userID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}

	if gotInput.Kind != event.KindBirth || gotInput.PlaceText != "Москва" || gotInput.Description != "рождение" {
		t.Errorf("данные события: получили %+v", gotInput)
	}
	if gotInput.Date == nil {
		t.Fatal("дата не передана в сервис")
	}
	if gotInput.Date.Raw != "12 мая 1904" || gotInput.Date.Calendar != dateexpr.CalendarJulian {
		t.Errorf("дата: получили %+v", gotInput.Date)
	}
	if gotInput.Date.Earliest == nil || gotInput.Date.Earliest.Format("2006-01-02") != "1904-05-12" {
		t.Errorf("earliest: получили %v, хотим 1904-05-12", gotInput.Date.Earliest)
	}
	if len(gotParticipants) != 2 || gotParticipants[0].PersonID != personID || gotParticipants[1].Role != event.RoleWitness {
		t.Errorf("участники: получили %+v", gotParticipants)
	}

	var response struct {
		ID   uuid.UUID `json:"id"`
		Kind string    `json:"kind"`
		Date *struct {
			Raw       string `json:"raw"`
			Precision string `json:"precision"`
			Earliest  string `json:"earliest"`
			Latest    string `json:"latest"`
		} `json:"date"`
		Version int64 `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("ответ не JSON: %v; тело: %q", err, rec.Body.String())
	}
	if response.ID != returned.ID || response.Kind != event.KindBirth || response.Version != 1 {
		t.Errorf("ответ: получили %+v", response)
	}
	if response.Date == nil || response.Date.Earliest != "1904-05-12" || response.Date.Latest != "1904-05-12" {
		t.Errorf("дата в ответе: получили %+v", response.Date)
	}
}

func TestHandlerGet(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	returned := sampleEvent(t, treeID)
	personID := uuid.New()

	fake := &fakeService{
		getFn: func(_ context.Context, gotUserID, gotEventID uuid.UUID) (event.Event, []event.Participant, error) {
			if gotUserID != userID || gotEventID != returned.ID {
				t.Errorf("получили user=%v event=%v, хотим %v %v", gotUserID, gotEventID, userID, returned.ID)
			}
			return returned, []event.Participant{{PersonID: personID, Role: event.RoleSubject, Position: 0}}, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/events/"+returned.ID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Event        eventResponse      `json:"event"`
		Participants []participantShape `json:"participants"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.Event.ID != returned.ID || body.Event.Date == nil || body.Event.Date.Raw != "12 мая 1904" {
		t.Errorf("событие: получили %+v", body.Event)
	}
	if len(body.Participants) != 1 || body.Participants[0].PersonID != personID || body.Participants[0].Role != event.RoleSubject {
		t.Errorf("участники: получили %+v", body.Participants)
	}
}

// eventResponse и participantShape — минимальные формы ответа для разбора.
type eventResponse struct {
	ID      uuid.UUID `json:"id"`
	TreeID  uuid.UUID `json:"treeId"`
	Kind    string    `json:"kind"`
	Version int64     `json:"version"`
	Date    *struct {
		Raw       string `json:"raw"`
		Calendar  string `json:"calendar"`
		Precision string `json:"precision"`
		Qualifier string `json:"qualifier"`
		Earliest  string `json:"earliest"`
		Latest    string `json:"latest"`
	} `json:"date"`
}

type participantShape struct {
	PersonID uuid.UUID `json:"personId"`
	Role     string    `json:"role"`
	Position int       `json:"position"`
}

func TestHandlerList(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	var gotKind string
	var gotLimit, gotOffset int

	t.Run("с фильтрами и пагинацией", func(t *testing.T) {
		fake := &fakeService{
			listFn: func(_ context.Context, gotUserID, gotTreeID uuid.UUID, kind string, limit, offset int) ([]event.Event, error) {
				if gotUserID != userID || gotTreeID != treeID {
					t.Errorf("получили user=%v tree=%v", gotUserID, gotTreeID)
				}
				gotKind, gotLimit, gotOffset = kind, limit, offset
				return []event.Event{sampleEvent(t, treeID)}, nil
			},
		}
		path := "/api/v1/trees/" + treeID.String() + "/events?kind=birth&limit=10&offset=5"
		rec := doRequest(t, newHandler(fake), http.MethodGet, path, "", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
		}
		if gotKind != event.KindBirth || gotLimit != 10 || gotOffset != 5 {
			t.Errorf("параметры: kind=%q limit=%d offset=%d", gotKind, gotLimit, gotOffset)
		}
		var body struct {
			Events []eventResponse `json:"events"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if len(body.Events) != 1 || body.Events[0].Kind != event.KindBirth {
			t.Errorf("события: получили %+v", body.Events)
		}
	})

	t.Run("пустой список — пустой массив", func(t *testing.T) {
		fake := &fakeService{
			listFn: func(context.Context, uuid.UUID, uuid.UUID, string, int, int) ([]event.Event, error) {
				return []event.Event{}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/trees/"+treeID.String()+"/events", "", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200", rec.Code)
		}
		var body struct {
			Events []json.RawMessage `json:"events"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if body.Events == nil {
			t.Errorf("events должен быть [], получили null: %s", rec.Body.String())
		}
	})
}

func TestHandlerUpdate(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	returned := sampleEvent(t, treeID)
	var gotInput event.EventInput

	fake := &fakeService{
		updateFn: func(_ context.Context, actorID, eventID uuid.UUID, in event.EventInput) (event.Event, error) {
			if actorID != userID || eventID != returned.ID {
				t.Errorf("получили actor=%v event=%v", actorID, eventID)
			}
			gotInput = in
			returned.PlaceText = in.PlaceText
			returned.Version = 2
			return returned, nil
		},
	}
	body := `{"kind":"birth","placeText":"Санкт-Петербург","participants":[{"personId":"` + uuid.NewString() + `","role":"subject"}]}`
	rec := doRequest(t, newHandler(fake), http.MethodPatch, "/api/v1/events/"+returned.ID.String(), body, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.PlaceText != "Санкт-Петербург" {
		t.Errorf("место: получили %q", gotInput.PlaceText)
	}
	var response eventResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if response.Version != 2 {
		t.Errorf("version: получили %d, хотим 2", response.Version)
	}
}

func TestHandlerDelete(t *testing.T) {
	userID := uuid.New()
	eventID := uuid.New()
	called := false

	fake := &fakeService{
		deleteFn: func(_ context.Context, actorID, gotEventID uuid.UUID) error {
			if actorID != userID || gotEventID != eventID {
				t.Errorf("получили actor=%v event=%v", actorID, gotEventID)
			}
			called = true
			return nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodDelete, "/api/v1/events/"+eventID.String(), "", userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if !called {
		t.Error("сервис Delete не вызван")
	}
	if rec.Body.Len() != 0 {
		t.Errorf("у 204 не должно быть тела, получили %q", rec.Body.String())
	}
}

func TestHandlerAddParticipant(t *testing.T) {
	userID := uuid.New()
	eventID := uuid.New()
	personID := uuid.New()
	var gotInput event.ParticipantInput

	fake := &fakeService{
		addParticipantFn: func(_ context.Context, actorID, gotEventID uuid.UUID, in event.ParticipantInput) (event.Participant, error) {
			if actorID != userID || gotEventID != eventID {
				t.Errorf("получили actor=%v event=%v", actorID, gotEventID)
			}
			gotInput = in
			return event.Participant{PersonID: in.PersonID, Role: in.Role, Position: in.Position}, nil
		},
	}
	body := `{"personId":"` + personID.String() + `","role":"witness","position":2}`
	rec := doRequest(t, newHandler(fake), http.MethodPost, "/api/v1/events/"+eventID.String()+"/participants", body, userID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.PersonID != personID || gotInput.Role != event.RoleWitness || gotInput.Position != 2 {
		t.Errorf("участник в сервис: получили %+v", gotInput)
	}
	var response participantShape
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if response.PersonID != personID || response.Role != event.RoleWitness || response.Position != 2 {
		t.Errorf("ответ: получили %+v", response)
	}
}

func TestHandlerRemoveParticipant(t *testing.T) {
	userID := uuid.New()
	eventID := uuid.New()
	personID := uuid.New()
	var gotPerson, gotRole string
	calls := 0

	fake := &fakeService{
		removeParticipantFn: func(_ context.Context, actorID, gotEventID, gotPersonID uuid.UUID, role string) error {
			if actorID != userID || gotEventID != eventID {
				t.Errorf("получили actor=%v event=%v", actorID, gotEventID)
			}
			calls++
			gotPerson, gotRole = gotPersonID.String(), role
			return nil
		},
	}
	handler := newHandler(fake)

	// Параметры в query.
	path := "/api/v1/events/" + eventID.String() + "/participants?personId=" + personID.String() + "&role=witness"
	rec := doRequest(t, handler, http.MethodDelete, path, "", userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if gotPerson != personID.String() || gotRole != event.RoleWitness {
		t.Errorf("участник: получили person=%q role=%q", gotPerson, gotRole)
	}

	// Параметры в теле: маршрут коллекции не содержит id участника.
	body := `{"personId":"` + personID.String() + `","role":"subject"}`
	rec = doRequest(t, handler, http.MethodDelete, "/api/v1/events/"+eventID.String()+"/participants", body, userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус с телом: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if gotRole != event.RoleSubject {
		t.Errorf("роль из тела: получили %q", gotRole)
	}
	if calls != 2 {
		t.Errorf("вызовов сервиса: получили %d, хотим 2", calls)
	}
}

func TestHandlerValidation(t *testing.T) {
	userID := uuid.New()
	eventID := uuid.NewString()
	treeID := uuid.NewString()
	personID := uuid.NewString()

	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"создание: битый JSON", http.MethodPost, "/api/v1/trees/" + treeID + "/events", `{"kind":`},
		{"создание: пустое тело", http.MethodPost, "/api/v1/trees/" + treeID + "/events", ""},
		{"создание: два объекта", http.MethodPost, "/api/v1/trees/" + treeID + "/events", `{"kind":"birth"}{"kind":"death"}`},
		{"создание: неверная дата", http.MethodPost, "/api/v1/trees/" + treeID + "/events",
			`{"kind":"birth","date":{"raw":"1900","earliest":"12.05.1904"},"participants":[]}`},
		{"создание: не UUID дерева", http.MethodPost, "/api/v1/trees/not-a-uuid/events", `{"kind":"birth"}`},
		{"чтение: не UUID", http.MethodGet, "/api/v1/events/not-a-uuid", ""},
		{"правка: битый JSON", http.MethodPatch, "/api/v1/events/" + eventID, `{"kind":`},
		{"удаление: не UUID", http.MethodDelete, "/api/v1/events/not-a-uuid", ""},
		{"участник: битый JSON", http.MethodPost, "/api/v1/events/" + eventID + "/participants", `{"personId":`},
		{"участник: пустая персона", http.MethodPost, "/api/v1/events/" + eventID + "/participants", `{"role":"subject"}`},
		{"удаление участника: без параметров", http.MethodDelete, "/api/v1/events/" + eventID + "/participants", ""},
		{"удаление участника: не UUID", http.MethodDelete,
			"/api/v1/events/" + eventID + "/participants?personId=not-a-uuid&role=subject", ""},
		{"удаление участника: без роли", http.MethodDelete,
			"/api/v1/events/" + eventID + "/participants?personId=" + personID, ""},
		{"список: limit не число", http.MethodGet, "/api/v1/trees/" + treeID + "/events?limit=много", ""},
		{"список: отрицательный offset", http.MethodGet, "/api/v1/trees/" + treeID + "/events?offset=-1", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, newHandler(&fakeService{}), tt.method, tt.path, tt.body, userID)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("статус: получили %d, хотим 400; тело: %s", rec.Code, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != "validation_error" {
				t.Errorf("код ошибки: получили %q, хотим validation_error", got)
			}
		})
	}
}

func TestHandlerErrorMapping(t *testing.T) {
	userID := uuid.New()
	eventID := uuid.New()

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"валидация", event.ErrValidation, http.StatusBadRequest, "validation_error"},
		{"не найдено", event.ErrNotFound, http.StatusNotFound, "not_found"},
		{"запрещено", event.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"внутренняя ошибка", errors.New("connection refused"), http.StatusInternalServerError, "internal_error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeService{
				getFn: func(context.Context, uuid.UUID, uuid.UUID) (event.Event, []event.Participant, error) {
					return event.Event{}, nil, tt.err
				},
			}
			rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/events/"+eventID.String(), "", userID)
			if rec.Code != tt.wantStatus {
				t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != tt.wantCode {
				t.Errorf("код ошибки: получили %q, хотим %q", got, tt.wantCode)
			}
		})
	}
}

func TestHandlerRegisterPrefix(t *testing.T) {
	userID := uuid.New()
	eventID := uuid.New()
	var gotEventID uuid.UUID

	fake := &fakeService{
		getFn: func(_ context.Context, _ uuid.UUID, id uuid.UUID) (event.Event, []event.Participant, error) {
			gotEventID = id
			return event.Event{ID: id, Kind: event.KindBirth}, []event.Participant{}, nil
		},
	}
	mux := http.NewServeMux()
	event.NewHandler(fake).Register(mux, "/api/v1/")

	rec := doRequest(t, mux, http.MethodGet, "/api/v1/events/"+eventID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	if gotEventID != eventID {
		t.Errorf("eventID из пути: получили %v, хотим %v", gotEventID, eventID)
	}

	// Метод вне маршрута получает 405 от ServeMux.
	rec = doRequest(t, mux, http.MethodPut, "/api/v1/events/"+eventID.String(), "", userID)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("статус для PUT /events/{id}: получили %d, хотим 405", rec.Code)
	}
}
