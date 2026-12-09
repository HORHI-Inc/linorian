package place_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/place"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

var errUnexpectedCall = errors.New("fake: неожиданный вызов сервиса")

// fakeService реализует place.ServiceAPI; незаданный метод считается ошибкой.
type fakeService struct {
	createFn     func(ctx context.Context, actorID, treeID uuid.UUID, in place.PlaceInput) (place.Place, error)
	getFn        func(ctx context.Context, userID, placeID uuid.UUID) (place.Place, error)
	listFn       func(ctx context.Context, userID, treeID uuid.UUID, q string) ([]place.Place, error)
	updateFn     func(ctx context.Context, actorID, placeID uuid.UUID, in place.PlaceInput) (place.Place, error)
	deleteFn     func(ctx context.Context, actorID, placeID uuid.UUID) error
	addNameFn    func(ctx context.Context, actorID, placeID uuid.UUID, in place.NameInput) (place.Name, error)
	namesFn      func(ctx context.Context, userID, placeID uuid.UUID) ([]place.Name, error)
	updateNameFn func(ctx context.Context, actorID, nameID uuid.UUID, in place.NameInput) (place.Name, error)
	deleteNameFn func(ctx context.Context, actorID, nameID uuid.UUID) error
	mapFn        func(ctx context.Context, userID, treeID uuid.UUID) ([]place.MapPoint, error)
}

func (f *fakeService) Create(ctx context.Context, actorID, treeID uuid.UUID, in place.PlaceInput) (place.Place, error) {
	if f.createFn != nil {
		return f.createFn(ctx, actorID, treeID, in)
	}
	return place.Place{}, errUnexpectedCall
}

func (f *fakeService) Get(ctx context.Context, userID, placeID uuid.UUID) (place.Place, error) {
	if f.getFn != nil {
		return f.getFn(ctx, userID, placeID)
	}
	return place.Place{}, errUnexpectedCall
}

func (f *fakeService) List(ctx context.Context, userID, treeID uuid.UUID, q string) ([]place.Place, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID, treeID, q)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) Update(ctx context.Context, actorID, placeID uuid.UUID, in place.PlaceInput) (place.Place, error) {
	if f.updateFn != nil {
		return f.updateFn(ctx, actorID, placeID, in)
	}
	return place.Place{}, errUnexpectedCall
}

func (f *fakeService) Delete(ctx context.Context, actorID, placeID uuid.UUID) error {
	if f.deleteFn != nil {
		return f.deleteFn(ctx, actorID, placeID)
	}
	return errUnexpectedCall
}

func (f *fakeService) AddName(ctx context.Context, actorID, placeID uuid.UUID, in place.NameInput) (place.Name, error) {
	if f.addNameFn != nil {
		return f.addNameFn(ctx, actorID, placeID, in)
	}
	return place.Name{}, errUnexpectedCall
}

func (f *fakeService) Names(ctx context.Context, userID, placeID uuid.UUID) ([]place.Name, error) {
	if f.namesFn != nil {
		return f.namesFn(ctx, userID, placeID)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) UpdateName(ctx context.Context, actorID, nameID uuid.UUID, in place.NameInput) (place.Name, error) {
	if f.updateNameFn != nil {
		return f.updateNameFn(ctx, actorID, nameID, in)
	}
	return place.Name{}, errUnexpectedCall
}

func (f *fakeService) DeleteName(ctx context.Context, actorID, nameID uuid.UUID) error {
	if f.deleteNameFn != nil {
		return f.deleteNameFn(ctx, actorID, nameID)
	}
	return errUnexpectedCall
}

func (f *fakeService) MapPoints(ctx context.Context, userID, treeID uuid.UUID) ([]place.MapPoint, error) {
	if f.mapFn != nil {
		return f.mapFn(ctx, userID, treeID)
	}
	return nil, errUnexpectedCall
}

func newHandler(service place.ServiceAPI) http.Handler {
	mux := http.NewServeMux()
	place.NewHandler(service).Register(mux, "/api/v1")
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

func TestHandlerRequiresAuth(t *testing.T) {
	placeID := uuid.New()
	treeID := uuid.New()
	nameID := uuid.New()
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"список мест", http.MethodGet, "/api/v1/trees/" + treeID.String() + "/places", ""},
		{"создание места", http.MethodPost, "/api/v1/trees/" + treeID.String() + "/places", `{}`},
		{"чтение места", http.MethodGet, "/api/v1/places/" + placeID.String(), ""},
		{"правка места", http.MethodPatch, "/api/v1/places/" + placeID.String(), `{}`},
		{"удаление места", http.MethodDelete, "/api/v1/places/" + placeID.String(), ""},
		{"названия места", http.MethodGet, "/api/v1/places/" + placeID.String() + "/names", ""},
		{"добавление названия", http.MethodPost, "/api/v1/places/" + placeID.String() + "/names", `{}`},
		{"правка названия", http.MethodPatch, "/api/v1/place-names/" + nameID.String(), `{}`},
		{"удаление названия", http.MethodDelete, "/api/v1/place-names/" + nameID.String(), ""},
		{"карта дерева", http.MethodGet, "/api/v1/trees/" + treeID.String() + "/map", ""},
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
	placeID := uuid.New()
	parentID := uuid.New()
	var gotInput place.PlaceInput

	fake := &fakeService{
		createFn: func(_ context.Context, actorID, gotTreeID uuid.UUID, in place.PlaceInput) (place.Place, error) {
			if actorID != userID || gotTreeID != treeID {
				t.Errorf("получили actor=%v tree=%v, хотим %v %v", actorID, gotTreeID, userID, treeID)
			}
			gotInput = in
			return place.Place{
				ID:          placeID,
				TreeID:      treeID,
				ParentID:    in.ParentID,
				Kind:        in.Kind,
				CoordSource: in.CoordSource,
				License:     in.License,
				Notes:       in.Notes,
				Latitude:    in.Latitude,
				Longitude:   in.Longitude,
				Version:     1,
			}, nil
		},
	}

	body := `{"parentId":"` + parentID.String() + `","kind":"city","latitude":59.94,` +
		`"longitude":30.31,"coordSource":"manual","license":"CC0","notes":"центр"}`
	rec := doRequest(t, newHandler(fake), http.MethodPost,
		"/api/v1/trees/"+treeID.String()+"/places", body, userID)

	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.ParentID == nil || *gotInput.ParentID != parentID {
		t.Errorf("parentId: получили %v, хотим %v", gotInput.ParentID, parentID)
	}
	if gotInput.Kind != "city" || gotInput.CoordSource != "manual" ||
		gotInput.License != "CC0" || gotInput.Notes != "центр" {
		t.Errorf("вход места: получили %+v", gotInput)
	}
	if gotInput.Latitude == nil || *gotInput.Latitude != 59.94 ||
		gotInput.Longitude == nil || *gotInput.Longitude != 30.31 {
		t.Errorf("координаты: получили %v/%v", gotInput.Latitude, gotInput.Longitude)
	}

	var resp struct {
		ID        uuid.UUID  `json:"id"`
		TreeID    uuid.UUID  `json:"treeId"`
		ParentID  *uuid.UUID `json:"parentId"`
		Kind      string     `json:"kind"`
		Latitude  *float64   `json:"latitude"`
		Longitude *float64   `json:"longitude"`
		Version   int64      `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if resp.ID != placeID || resp.TreeID != treeID || resp.Kind != "city" || resp.Version != 1 {
		t.Errorf("ответ: получили %+v", resp)
	}
	if resp.ParentID == nil || *resp.ParentID != parentID {
		t.Errorf("parentId в ответе: получили %v", resp.ParentID)
	}
	if resp.Latitude == nil || *resp.Latitude != 59.94 {
		t.Errorf("latitude в ответе: получили %v", resp.Latitude)
	}
}

func TestHandlerList(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	parentID := uuid.New()

	t.Run("список с поиском", func(t *testing.T) {
		fake := &fakeService{
			listFn: func(_ context.Context, gotUserID, gotTreeID uuid.UUID, q string) ([]place.Place, error) {
				if gotUserID != userID || gotTreeID != treeID {
					t.Errorf("получили user=%v tree=%v", gotUserID, gotTreeID)
				}
				if q != "Петер" {
					t.Errorf("q = %q, хотим Петер", q)
				}
				return []place.Place{
					{ID: uuid.New(), TreeID: treeID, Kind: "city", Version: 1},
					{ID: uuid.New(), TreeID: treeID, ParentID: &parentID, Kind: "region", Version: 2},
				}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/trees/"+treeID.String()+"/places?q=Петер", "", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Places []struct {
				ID       uuid.UUID  `json:"id"`
				Kind     string     `json:"kind"`
				ParentID *uuid.UUID `json:"parentId"`
			} `json:"places"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if len(body.Places) != 2 || body.Places[1].Kind != "region" ||
			body.Places[1].ParentID == nil || *body.Places[1].ParentID != parentID {
			t.Errorf("места: получили %+v", body.Places)
		}
	})

	t.Run("пустой список — пустой массив", func(t *testing.T) {
		fake := &fakeService{
			listFn: func(context.Context, uuid.UUID, uuid.UUID, string) ([]place.Place, error) {
				return []place.Place{}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/trees/"+treeID.String()+"/places", "", userID)
		var body struct {
			Places []json.RawMessage `json:"places"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if body.Places == nil {
			t.Errorf("places должен быть [], получили null: %s", rec.Body.String())
		}
	})
}

func TestHandlerGet(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	placeID := uuid.New()
	parentID := uuid.New()
	start, end := 1703, 1914

	fake := &fakeService{
		getFn: func(_ context.Context, gotUserID, gotPlaceID uuid.UUID) (place.Place, error) {
			if gotUserID != userID || gotPlaceID != placeID {
				t.Errorf("получили user=%v place=%v", gotUserID, gotPlaceID)
			}
			return place.Place{
				ID: placeID, TreeID: treeID, ParentID: &parentID, Kind: "city",
				CoordSource: "wikidata", License: "CC0", Notes: "историческое",
				Latitude: floatPtr(59.94), Longitude: floatPtr(30.31), Version: 4,
			}, nil
		},
		namesFn: func(_ context.Context, gotUserID, gotPlaceID uuid.UUID) ([]place.Name, error) {
			if gotUserID != userID || gotPlaceID != placeID {
				t.Errorf("Names: получили user=%v place=%v", gotUserID, gotPlaceID)
			}
			return []place.Name{{
				ID: uuid.New(), TreeID: treeID, PlaceID: placeID,
				Name: "Санкт-Петербург", Language: "ru", Transliteration: "Sankt-Peterburg",
				PeriodStart: &start, PeriodEnd: &end, Preferred: true,
			}}, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/places/"+placeID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		ID        uuid.UUID  `json:"id"`
		TreeID    uuid.UUID  `json:"treeId"`
		ParentID  *uuid.UUID `json:"parentId"`
		Kind      string     `json:"kind"`
		Latitude  *float64   `json:"latitude"`
		Longitude *float64   `json:"longitude"`
		Version   int64      `json:"version"`
		Names     []struct {
			Name            string `json:"name"`
			Language        string `json:"language"`
			Transliteration string `json:"transliteration"`
			PeriodStart     *int   `json:"periodStart"`
			PeriodEnd       *int   `json:"periodEnd"`
			Preferred       bool   `json:"preferred"`
		} `json:"names"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.ID != placeID || body.Kind != "city" || body.Version != 4 ||
		body.Latitude == nil || *body.Latitude != 59.94 {
		t.Errorf("место: получили %+v", body)
	}
	if body.ParentID == nil || *body.ParentID != parentID {
		t.Errorf("parentId: получили %v", body.ParentID)
	}
	if len(body.Names) != 1 || body.Names[0].Name != "Санкт-Петербург" ||
		body.Names[0].Language != "ru" || !body.Names[0].Preferred {
		t.Errorf("названия: получили %+v", body.Names)
	}
	if body.Names[0].PeriodStart == nil || *body.Names[0].PeriodStart != start ||
		body.Names[0].PeriodEnd == nil || *body.Names[0].PeriodEnd != end {
		t.Errorf("период названия: получили %+v", body.Names[0])
	}
}

func TestHandlerUpdate(t *testing.T) {
	userID := uuid.New()
	placeID := uuid.New()
	var gotInput place.PlaceInput

	fake := &fakeService{
		updateFn: func(_ context.Context, actorID, gotPlaceID uuid.UUID, in place.PlaceInput) (place.Place, error) {
			if actorID != userID || gotPlaceID != placeID {
				t.Errorf("получили actor=%v place=%v", actorID, gotPlaceID)
			}
			gotInput = in
			return place.Place{ID: placeID, Kind: in.Kind, Version: in.Version + 1}, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodPatch, "/api/v1/places/"+placeID.String(),
		`{"kind":"town","latitude":55.75,"longitude":37.61,"coordSource":"osm","version":3}`, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.Kind != "town" || gotInput.CoordSource != "osm" || gotInput.Version != 3 {
		t.Errorf("вход: получили %+v", gotInput)
	}
	if gotInput.Latitude == nil || *gotInput.Latitude != 55.75 {
		t.Errorf("широта: получили %v", gotInput.Latitude)
	}

	var body struct {
		Version int64 `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.Version != 4 {
		t.Errorf("версия в ответе: получили %d, хотим 4", body.Version)
	}
}

func TestHandlerDelete(t *testing.T) {
	userID := uuid.New()
	placeID := uuid.New()
	called := false

	fake := &fakeService{
		deleteFn: func(_ context.Context, actorID, gotPlaceID uuid.UUID) error {
			if actorID != userID || gotPlaceID != placeID {
				t.Errorf("получили actor=%v place=%v", actorID, gotPlaceID)
			}
			called = true
			return nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodDelete, "/api/v1/places/"+placeID.String(), "", userID)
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

func TestHandlerNames(t *testing.T) {
	userID := uuid.New()
	placeID := uuid.New()
	treeID := uuid.New()

	t.Run("список названий", func(t *testing.T) {
		fake := &fakeService{
			namesFn: func(_ context.Context, gotUserID, gotPlaceID uuid.UUID) ([]place.Name, error) {
				if gotUserID != userID || gotPlaceID != placeID {
					t.Errorf("получили user=%v place=%v", gotUserID, gotPlaceID)
				}
				return []place.Name{{
					ID: uuid.New(), TreeID: treeID, PlaceID: placeID,
					Name: "Петроград", Language: "ru", Preferred: true,
				}}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/places/"+placeID.String()+"/names", "", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Names []struct {
				Name      string `json:"name"`
				PlaceID   string `json:"placeId"`
				Preferred bool   `json:"preferred"`
			} `json:"names"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if len(body.Names) != 1 || body.Names[0].Name != "Петроград" ||
			body.Names[0].PlaceID != placeID.String() || !body.Names[0].Preferred {
			t.Errorf("названия: получили %+v", body.Names)
		}
	})

	t.Run("пустой список — пустой массив", func(t *testing.T) {
		fake := &fakeService{
			namesFn: func(context.Context, uuid.UUID, uuid.UUID) ([]place.Name, error) {
				return []place.Name{}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/places/"+placeID.String()+"/names", "", userID)
		var body struct {
			Names []json.RawMessage `json:"names"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if body.Names == nil {
			t.Errorf("names должен быть [], получили null: %s", rec.Body.String())
		}
	})
}

func TestHandlerAddName(t *testing.T) {
	userID := uuid.New()
	placeID := uuid.New()
	nameID := uuid.New()
	treeID := uuid.New()
	start, end := 1914, 1924
	var gotInput place.NameInput

	fake := &fakeService{
		addNameFn: func(_ context.Context, actorID, gotPlaceID uuid.UUID, in place.NameInput) (place.Name, error) {
			if actorID != userID || gotPlaceID != placeID {
				t.Errorf("получили actor=%v place=%v", actorID, gotPlaceID)
			}
			gotInput = in
			return place.Name{
				ID: nameID, TreeID: treeID, PlaceID: placeID,
				Name: in.Name, Language: in.Language, Transliteration: in.Transliteration,
				PeriodStart: in.PeriodStart, PeriodEnd: in.PeriodEnd, Preferred: in.Preferred,
			}, nil
		},
	}
	body := `{"name":"Петроград","language":"ru","transliteration":"Petrograd",` +
		`"periodStart":1914,"periodEnd":1924,"preferred":true}`
	rec := doRequest(t, newHandler(fake), http.MethodPost,
		"/api/v1/places/"+placeID.String()+"/names", body, userID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.Name != "Петроград" || gotInput.Language != "ru" ||
		gotInput.Transliteration != "Petrograd" || !gotInput.Preferred {
		t.Errorf("вход названия: получили %+v", gotInput)
	}
	if gotInput.PeriodStart == nil || *gotInput.PeriodStart != start ||
		gotInput.PeriodEnd == nil || *gotInput.PeriodEnd != end {
		t.Errorf("период: получили %+v", gotInput)
	}

	var resp struct {
		ID        uuid.UUID `json:"id"`
		PlaceID   uuid.UUID `json:"placeId"`
		Name      string    `json:"name"`
		Preferred bool      `json:"preferred"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if resp.ID != nameID || resp.PlaceID != placeID || resp.Name != "Петроград" || !resp.Preferred {
		t.Errorf("ответ: получили %+v", resp)
	}
}

func TestHandlerUpdateName(t *testing.T) {
	userID := uuid.New()
	nameID := uuid.New()
	var gotInput place.NameInput

	fake := &fakeService{
		updateNameFn: func(_ context.Context, actorID, gotNameID uuid.UUID, in place.NameInput) (place.Name, error) {
			if actorID != userID || gotNameID != nameID {
				t.Errorf("получили actor=%v name=%v", actorID, gotNameID)
			}
			gotInput = in
			return place.Name{ID: nameID, Name: in.Name, Preferred: in.Preferred}, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodPatch,
		"/api/v1/place-names/"+nameID.String(), `{"name":"Ленинград","preferred":true}`, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.Name != "Ленинград" || !gotInput.Preferred {
		t.Errorf("вход: получили %+v", gotInput)
	}
}

func TestHandlerDeleteName(t *testing.T) {
	userID := uuid.New()
	nameID := uuid.New()
	called := false

	fake := &fakeService{
		deleteNameFn: func(_ context.Context, actorID, gotNameID uuid.UUID) error {
			if actorID != userID || gotNameID != nameID {
				t.Errorf("получили actor=%v name=%v", actorID, gotNameID)
			}
			called = true
			return nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodDelete,
		"/api/v1/place-names/"+nameID.String(), "", userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if !called {
		t.Error("сервис DeleteName не вызван")
	}
}

func TestHandlerMapPoints(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()

	t.Run("точки", func(t *testing.T) {
		fake := &fakeService{
			mapFn: func(_ context.Context, gotUserID, gotTreeID uuid.UUID) ([]place.MapPoint, error) {
				if gotUserID != userID || gotTreeID != treeID {
					t.Errorf("получили user=%v tree=%v", gotUserID, gotTreeID)
				}
				return []place.MapPoint{{
					ID: uuid.New(), Display: "Санкт-Петербург", Kind: "city",
					Latitude: 59.94, Longitude: 30.31,
				}}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/trees/"+treeID.String()+"/map", "", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Points []struct {
				Display   string  `json:"display"`
				Kind      string  `json:"kind"`
				Latitude  float64 `json:"latitude"`
				Longitude float64 `json:"longitude"`
			} `json:"points"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if len(body.Points) != 1 || body.Points[0].Display != "Санкт-Петербург" ||
			body.Points[0].Latitude != 59.94 || body.Points[0].Longitude != 30.31 {
			t.Errorf("точки: получили %+v", body.Points)
		}
	})

	t.Run("пустая карта — пустой массив", func(t *testing.T) {
		fake := &fakeService{
			mapFn: func(context.Context, uuid.UUID, uuid.UUID) ([]place.MapPoint, error) {
				return []place.MapPoint{}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/trees/"+treeID.String()+"/map", "", userID)
		var body struct {
			Points []json.RawMessage `json:"points"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if body.Points == nil {
			t.Errorf("points должен быть [], получили null: %s", rec.Body.String())
		}
	})
}

func TestHandlerValidation(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.NewString()
	placeID := uuid.NewString()
	nameID := uuid.NewString()

	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"создание места: битый JSON", http.MethodPost,
			"/api/v1/trees/" + treeID + "/places", `{"kind":`},
		{"создание места: пустое тело", http.MethodPost,
			"/api/v1/trees/" + treeID + "/places", ""},
		{"создание места: два объекта", http.MethodPost,
			"/api/v1/trees/" + treeID + "/places", `{}` + `{}`},
		{"создание места: широта строкой", http.MethodPost,
			"/api/v1/trees/" + treeID + "/places", `{"latitude":"север"}`},
		{"создание места: родитель не UUID", http.MethodPost,
			"/api/v1/trees/" + treeID + "/places", `{"parentId":"город"}`},
		{"список мест: не UUID дерева", http.MethodGet,
			"/api/v1/trees/not-a-uuid/places", ""},
		{"чтение места: не UUID", http.MethodGet, "/api/v1/places/not-a-uuid", ""},
		{"правка места: не UUID", http.MethodPatch, "/api/v1/places/not-a-uuid", `{}`},
		{"удаление места: не UUID", http.MethodDelete, "/api/v1/places/not-a-uuid", ""},
		{"названия: не UUID места", http.MethodGet, "/api/v1/places/not-a-uuid/names", ""},
		{"добавление названия: битый JSON", http.MethodPost,
			"/api/v1/places/" + placeID + "/names", `{"name":`},
		{"добавление названия: период строкой", http.MethodPost,
			"/api/v1/places/" + placeID + "/names", `{"name":"Петроград","periodStart":"давно"}`},
		{"правка названия: не UUID", http.MethodPatch, "/api/v1/place-names/not-a-uuid", `{}`},
		{"удаление названия: не UUID", http.MethodDelete, "/api/v1/place-names/" + nameID[:4], ""},
		{"карта: не UUID дерева", http.MethodGet, "/api/v1/trees/not-a-uuid/map", ""},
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

	// Доменная ошибка валидации от сервиса тоже превращается в 400.
	t.Run("нулевой родитель от сервиса", func(t *testing.T) {
		fake := &fakeService{
			createFn: func(context.Context, uuid.UUID, uuid.UUID, place.PlaceInput) (place.Place, error) {
				return place.Place{}, place.ErrValidation
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodPost,
			"/api/v1/trees/"+treeID+"/places", `{}`, userID)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("статус: получили %d, хотим 400; тело: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestHandlerErrorMapping(t *testing.T) {
	userID := uuid.New()
	placeID := uuid.New()

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"валидация", place.ErrValidation, http.StatusBadRequest, "validation_error"},
		{"не найдено", place.ErrNotFound, http.StatusNotFound, "not_found"},
		{"запрещено", place.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"конфликт", place.ErrConflict, http.StatusConflict, "conflict"},
		{"конфликт версий", place.ErrVersionConflict, http.StatusConflict, "conflict"},
		{"внутренняя ошибка", errors.New("connection refused"), http.StatusInternalServerError, "internal_error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeService{
				getFn: func(context.Context, uuid.UUID, uuid.UUID) (place.Place, error) {
					return place.Place{}, tt.err
				},
			}
			rec := doRequest(t, newHandler(fake), http.MethodGet,
				"/api/v1/places/"+placeID.String(), "", userID)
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
	placeID := uuid.New()

	fake := &fakeService{
		getFn: func(_ context.Context, _ uuid.UUID, id uuid.UUID) (place.Place, error) {
			return place.Place{ID: id}, nil
		},
		namesFn: func(context.Context, uuid.UUID, uuid.UUID) ([]place.Name, error) {
			return nil, nil
		},
	}
	mux := http.NewServeMux()
	place.NewHandler(fake).Register(mux, "/api/v1/")

	rec := doRequest(t, mux, http.MethodGet, "/api/v1/places/"+placeID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}

	// Метод вне маршрута получает 405 от ServeMux.
	rec = doRequest(t, mux, http.MethodPut, "/api/v1/places/"+placeID.String(), "", userID)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("статус для PUT: получили %d, хотим 405", rec.Code)
	}

	// Соседний маршрут дерева на месте: карта.
	fake.mapFn = func(context.Context, uuid.UUID, uuid.UUID) ([]place.MapPoint, error) {
		return nil, nil
	}
	rec = doRequest(t, mux, http.MethodGet, "/api/v1/trees/"+uuid.NewString()+"/map", "", userID)
	if rec.Code != http.StatusOK {
		t.Errorf("статус карты: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
}
