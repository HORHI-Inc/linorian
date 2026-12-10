package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/archive"
	"github.com/HORHI-Inc/linorian/apps/api/internal/assertion"
	"github.com/HORHI-Inc/linorian/apps/api/internal/event"
	"github.com/HORHI-Inc/linorian/apps/api/internal/export"
	"github.com/HORHI-Inc/linorian/apps/api/internal/family"
	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
	"github.com/HORHI-Inc/linorian/apps/api/internal/invitations"
	"github.com/HORHI-Inc/linorian/apps/api/internal/media"
	"github.com/HORHI-Inc/linorian/apps/api/internal/person"
	"github.com/HORHI-Inc/linorian/apps/api/internal/place"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/config"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/source"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/HORHI-Inc/linorian/apps/api/internal/treeview"
	"github.com/google/uuid"
)

var errFakeUnexpected = errors.New("фейк: неожиданный вызов сервиса")

// fakeAuth реализует identity.AuthService; не заданный метод считается ошибкой.
type fakeAuth struct {
	userByTokenFn   func(ctx context.Context, token string) (identity.User, error)
	authenticateFn  func(ctx context.Context, email, password string) (identity.User, error)
	createSessionFn func(ctx context.Context, userID uuid.UUID) (string, time.Time, error)
}

func (f *fakeAuth) Register(context.Context, string, string, string) (identity.User, error) {
	return identity.User{}, errFakeUnexpected
}

func (f *fakeAuth) Authenticate(ctx context.Context, email, password string) (identity.User, error) {
	if f.authenticateFn != nil {
		return f.authenticateFn(ctx, email, password)
	}
	return identity.User{}, errFakeUnexpected
}

func (f *fakeAuth) CreateSession(ctx context.Context, userID uuid.UUID) (string, time.Time, error) {
	if f.createSessionFn != nil {
		return f.createSessionFn(ctx, userID)
	}
	return "", time.Time{}, errFakeUnexpected
}

func (f *fakeAuth) UserByToken(ctx context.Context, token string) (identity.User, error) {
	if f.userByTokenFn != nil {
		return f.userByTokenFn(ctx, token)
	}
	return identity.User{}, errFakeUnexpected
}

func (f *fakeAuth) RevokeSession(context.Context, string) error {
	return errFakeUnexpected
}

// fakeTrees реализует treeAccess; для маршрутизации достаточно ListForUser,
// для истории — RoleOf.
type fakeTrees struct {
	listFn   func(ctx context.Context, userID uuid.UUID) ([]trees.Tree, error)
	roleOfFn func(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

func (f *fakeTrees) Create(context.Context, uuid.UUID, string) (trees.Tree, error) {
	return trees.Tree{}, errFakeUnexpected
}

func (f *fakeTrees) ListForUser(ctx context.Context, userID uuid.UUID) ([]trees.Tree, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID)
	}
	return nil, errFakeUnexpected
}

func (f *fakeTrees) Get(context.Context, uuid.UUID, uuid.UUID) (trees.Tree, authz.Role, error) {
	return trees.Tree{}, "", errFakeUnexpected
}

func (f *fakeTrees) Rename(context.Context, uuid.UUID, uuid.UUID, string) (trees.Tree, error) {
	return trees.Tree{}, errFakeUnexpected
}

func (f *fakeTrees) Delete(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeTrees) Members(context.Context, uuid.UUID, uuid.UUID) ([]trees.Member, error) {
	return nil, errFakeUnexpected
}

func (f *fakeTrees) SetRole(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, authz.Role) error {
	return errFakeUnexpected
}

func (f *fakeTrees) RemoveMember(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeTrees) RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error) {
	if f.roleOfFn != nil {
		return f.roleOfFn(ctx, userID, treeID)
	}
	return "", errFakeUnexpected
}

// fakePersons реализует person.ServiceAPI. Чтения по умолчанию пустые, чтобы
// проверять само монтирование маршрутов; записи без настройки — неожиданный
// вызов.
type fakePersons struct {
	listFn  func(ctx context.Context, userID, treeID uuid.UUID, limit, offset int) ([]person.Person, error)
	getFn   func(ctx context.Context, userID, personID uuid.UUID) (person.Person, error)
	namesFn func(ctx context.Context, userID, personID uuid.UUID) ([]person.Name, error)
}

func (f *fakePersons) Create(context.Context, uuid.UUID, uuid.UUID, person.CreateInput) (person.Person, error) {
	return person.Person{}, errFakeUnexpected
}

func (f *fakePersons) Get(ctx context.Context, userID, personID uuid.UUID) (person.Person, error) {
	if f.getFn != nil {
		return f.getFn(ctx, userID, personID)
	}
	return person.Person{}, nil
}

func (f *fakePersons) List(ctx context.Context, userID, treeID uuid.UUID, limit, offset int) ([]person.Person, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID, treeID, limit, offset)
	}
	return nil, nil
}

func (f *fakePersons) Update(context.Context, uuid.UUID, uuid.UUID, person.UpdatePatch) (person.Person, error) {
	return person.Person{}, errFakeUnexpected
}

func (f *fakePersons) Delete(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakePersons) AddName(context.Context, uuid.UUID, uuid.UUID, person.NameInput) (person.Name, error) {
	return person.Name{}, errFakeUnexpected
}

func (f *fakePersons) Names(ctx context.Context, userID, personID uuid.UUID) ([]person.Name, error) {
	if f.namesFn != nil {
		return f.namesFn(ctx, userID, personID)
	}
	return nil, nil
}

func (f *fakePersons) UpdateName(context.Context, uuid.UUID, uuid.UUID, person.NameInput) (person.Name, error) {
	return person.Name{}, errFakeUnexpected
}

func (f *fakePersons) DeleteName(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

// fakeFamily реализует family.ServiceAPI; чтения по умолчанию пустые.
type fakeFamily struct {
	listUnionsFn func(ctx context.Context, userID, treeID uuid.UUID) ([]family.Union, error)
	listLinksFn  func(ctx context.Context, userID, treeID uuid.UUID) ([]family.Link, error)
	getUnionFn   func(ctx context.Context, userID, unionID uuid.UUID) (family.Union, []family.Partner, error)
}

func (f *fakeFamily) CreateUnion(context.Context, uuid.UUID, uuid.UUID, family.UnionInput, []family.PartnerInput) (family.Union, error) {
	return family.Union{}, errFakeUnexpected
}

func (f *fakeFamily) GetUnion(ctx context.Context, userID, unionID uuid.UUID) (family.Union, []family.Partner, error) {
	if f.getUnionFn != nil {
		return f.getUnionFn(ctx, userID, unionID)
	}
	return family.Union{}, nil, nil
}

func (f *fakeFamily) UpdateUnion(context.Context, uuid.UUID, uuid.UUID, family.UnionInput) (family.Union, error) {
	return family.Union{}, errFakeUnexpected
}

func (f *fakeFamily) DeleteUnion(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeFamily) ListUnions(ctx context.Context, userID, treeID uuid.UUID) ([]family.Union, error) {
	if f.listUnionsFn != nil {
		return f.listUnionsFn(ctx, userID, treeID)
	}
	return nil, nil
}

func (f *fakeFamily) AddPartner(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeFamily) RemovePartner(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeFamily) CreateLink(context.Context, uuid.UUID, uuid.UUID, family.LinkInput) (family.Link, error) {
	return family.Link{}, errFakeUnexpected
}

func (f *fakeFamily) ListLinks(ctx context.Context, userID, treeID uuid.UUID) ([]family.Link, error) {
	if f.listLinksFn != nil {
		return f.listLinksFn(ctx, userID, treeID)
	}
	return nil, nil
}

func (f *fakeFamily) DeleteLink(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

// fakeEvents реализует event.ServiceAPI; чтения по умолчанию пустые.
type fakeEvents struct {
	listFn func(ctx context.Context, userID, treeID uuid.UUID, kind string, limit, offset int) ([]event.Event, error)
	getFn  func(ctx context.Context, userID, eventID uuid.UUID) (event.Event, []event.Participant, error)
}

func (f *fakeEvents) Create(context.Context, uuid.UUID, uuid.UUID, event.EventInput, []event.ParticipantInput) (event.Event, error) {
	return event.Event{}, errFakeUnexpected
}

func (f *fakeEvents) Get(ctx context.Context, userID, eventID uuid.UUID) (event.Event, []event.Participant, error) {
	if f.getFn != nil {
		return f.getFn(ctx, userID, eventID)
	}
	return event.Event{}, nil, nil
}

func (f *fakeEvents) List(ctx context.Context, userID, treeID uuid.UUID, kind string, limit, offset int) ([]event.Event, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID, treeID, kind, limit, offset)
	}
	return nil, nil
}

func (f *fakeEvents) Update(context.Context, uuid.UUID, uuid.UUID, event.EventInput) (event.Event, error) {
	return event.Event{}, errFakeUnexpected
}

func (f *fakeEvents) Delete(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeEvents) AddParticipant(context.Context, uuid.UUID, uuid.UUID, event.ParticipantInput) (event.Participant, error) {
	return event.Participant{}, errFakeUnexpected
}

func (f *fakeEvents) RemoveParticipant(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) error {
	return errFakeUnexpected
}

// fakeSources реализует source.ServiceAPI. Чтения по умолчанию пустые, чтобы
// проверять монтирование маршрутов; записи без настройки — неожиданный вызов.
type fakeSources struct {
	listRepositoriesFn func(ctx context.Context, userID, treeID uuid.UUID) ([]source.Repository, error)
	listSourcesFn      func(ctx context.Context, userID, treeID uuid.UUID) ([]source.Source, error)
	listCitationsFn    func(ctx context.Context, userID, sourceID uuid.UUID) ([]source.Citation, error)
}

func (f *fakeSources) CreateRepository(context.Context, uuid.UUID, uuid.UUID, source.RepositoryInput) (source.Repository, error) {
	return source.Repository{}, errFakeUnexpected
}

func (f *fakeSources) GetRepository(context.Context, uuid.UUID, uuid.UUID) (source.Repository, error) {
	return source.Repository{}, nil
}

func (f *fakeSources) ListRepositories(ctx context.Context, userID, treeID uuid.UUID) ([]source.Repository, error) {
	if f.listRepositoriesFn != nil {
		return f.listRepositoriesFn(ctx, userID, treeID)
	}
	return nil, nil
}

func (f *fakeSources) UpdateRepository(context.Context, uuid.UUID, uuid.UUID, source.RepositoryInput) (source.Repository, error) {
	return source.Repository{}, errFakeUnexpected
}

func (f *fakeSources) DeleteRepository(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeSources) CreateSource(context.Context, uuid.UUID, uuid.UUID, source.SourceInput) (source.Source, error) {
	return source.Source{}, errFakeUnexpected
}

func (f *fakeSources) GetSource(context.Context, uuid.UUID, uuid.UUID) (source.Source, error) {
	return source.Source{}, nil
}

func (f *fakeSources) ListSources(ctx context.Context, userID, treeID uuid.UUID) ([]source.Source, error) {
	if f.listSourcesFn != nil {
		return f.listSourcesFn(ctx, userID, treeID)
	}
	return nil, nil
}

func (f *fakeSources) SearchSources(context.Context, uuid.UUID, uuid.UUID, string) ([]source.Source, error) {
	return nil, nil
}

func (f *fakeSources) UpdateSource(context.Context, uuid.UUID, uuid.UUID, source.SourceInput) (source.Source, error) {
	return source.Source{}, errFakeUnexpected
}

func (f *fakeSources) DeleteSource(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeSources) CreateCitation(context.Context, uuid.UUID, uuid.UUID, source.CitationInput) (source.Citation, error) {
	return source.Citation{}, errFakeUnexpected
}

func (f *fakeSources) GetCitation(context.Context, uuid.UUID, uuid.UUID) (source.Citation, error) {
	return source.Citation{}, nil
}

func (f *fakeSources) ListCitations(ctx context.Context, userID, sourceID uuid.UUID) ([]source.Citation, error) {
	if f.listCitationsFn != nil {
		return f.listCitationsFn(ctx, userID, sourceID)
	}
	return nil, nil
}

func (f *fakeSources) UpdateCitation(context.Context, uuid.UUID, uuid.UUID, source.CitationInput) (source.Citation, error) {
	return source.Citation{}, errFakeUnexpected
}

func (f *fakeSources) DeleteCitation(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

// fakeAssertions реализует assertion.ServiceAPI; списки по умолчанию пустые.
type fakeAssertions struct {
	listFn func(ctx context.Context, userID, treeID uuid.UUID, subjectType string, subjectID uuid.UUID) ([]assertion.Assertion, error)
}

func (f *fakeAssertions) Create(context.Context, uuid.UUID, uuid.UUID, assertion.Input) (assertion.Assertion, error) {
	return assertion.Assertion{}, errFakeUnexpected
}

func (f *fakeAssertions) Get(context.Context, uuid.UUID, uuid.UUID) (assertion.Assertion, error) {
	return assertion.Assertion{}, nil
}

func (f *fakeAssertions) List(ctx context.Context, userID, treeID uuid.UUID, subjectType string, subjectID uuid.UUID) ([]assertion.Assertion, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID, treeID, subjectType, subjectID)
	}
	return nil, nil
}

func (f *fakeAssertions) Update(context.Context, uuid.UUID, uuid.UUID, assertion.UpdateInput) (assertion.Assertion, error) {
	return assertion.Assertion{}, errFakeUnexpected
}

func (f *fakeAssertions) Delete(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeAssertions) Evidence(context.Context, uuid.UUID, uuid.UUID) ([]assertion.Evidence, error) {
	return nil, nil
}

func (f *fakeAssertions) AddEvidence(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string, string) (assertion.Evidence, error) {
	return assertion.Evidence{}, errFakeUnexpected
}

func (f *fakeAssertions) RemoveEvidence(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) error {
	return errFakeUnexpected
}

// fakeMedia реализует media.ServiceAPI; список по умолчанию пустой. Загрузка,
// правка и чтение содержимого без настройки — неожиданный вызов: nil-ридер из
// «пустого» Content уронил бы обработчик.
type fakeMedia struct {
	listFn func(ctx context.Context, userID, treeID uuid.UUID, kind string) ([]media.Object, error)
}

func (f *fakeMedia) Upload(context.Context, uuid.UUID, uuid.UUID, media.UploadInput, io.Reader) (media.Object, bool, error) {
	return media.Object{}, false, errFakeUnexpected
}

func (f *fakeMedia) Get(context.Context, uuid.UUID, uuid.UUID) (media.Object, error) {
	return media.Object{}, nil
}

func (f *fakeMedia) List(ctx context.Context, userID, treeID uuid.UUID, kind string) ([]media.Object, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID, treeID, kind)
	}
	return nil, nil
}

func (f *fakeMedia) Update(context.Context, uuid.UUID, uuid.UUID, media.UpdateInput) (media.Object, error) {
	return media.Object{}, errFakeUnexpected
}

func (f *fakeMedia) Delete(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeMedia) Link(context.Context, uuid.UUID, uuid.UUID, media.LinkInput) (media.Link, error) {
	return media.Link{}, errFakeUnexpected
}

func (f *fakeMedia) Unlink(context.Context, uuid.UUID, uuid.UUID, string, uuid.UUID, string) error {
	return errFakeUnexpected
}

func (f *fakeMedia) Content(context.Context, uuid.UUID, uuid.UUID) (io.ReadCloser, media.Object, error) {
	return nil, media.Object{}, errFakeUnexpected
}

// fakePlaces реализует place.ServiceAPI; списки и карта по умолчанию пустые.
type fakePlaces struct {
	listFn func(ctx context.Context, userID, treeID uuid.UUID, q string) ([]place.Place, error)
	mapFn  func(ctx context.Context, userID, treeID uuid.UUID) ([]place.MapPoint, error)
}

func (f *fakePlaces) Create(context.Context, uuid.UUID, uuid.UUID, place.PlaceInput) (place.Place, error) {
	return place.Place{}, errFakeUnexpected
}

func (f *fakePlaces) Get(context.Context, uuid.UUID, uuid.UUID) (place.Place, error) {
	return place.Place{}, nil
}

func (f *fakePlaces) List(ctx context.Context, userID, treeID uuid.UUID, q string) ([]place.Place, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID, treeID, q)
	}
	return nil, nil
}

func (f *fakePlaces) Update(context.Context, uuid.UUID, uuid.UUID, place.PlaceInput) (place.Place, error) {
	return place.Place{}, errFakeUnexpected
}

func (f *fakePlaces) Delete(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakePlaces) AddName(context.Context, uuid.UUID, uuid.UUID, place.NameInput) (place.Name, error) {
	return place.Name{}, errFakeUnexpected
}

func (f *fakePlaces) Names(context.Context, uuid.UUID, uuid.UUID) ([]place.Name, error) {
	return nil, nil
}

func (f *fakePlaces) UpdateName(context.Context, uuid.UUID, uuid.UUID, place.NameInput) (place.Name, error) {
	return place.Name{}, errFakeUnexpected
}

func (f *fakePlaces) DeleteName(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakePlaces) MapPoints(ctx context.Context, userID, treeID uuid.UUID) ([]place.MapPoint, error) {
	if f.mapFn != nil {
		return f.mapFn(ctx, userID, treeID)
	}
	return nil, nil
}

// fakeRevisions реализует revisionLister: строки истории для маршрута.
type fakeRevisions struct {
	listFn func(ctx context.Context, treeID uuid.UUID, entityType string, entityID uuid.UUID, limit int) ([]revision.Row, error)
}

func (f *fakeRevisions) List(ctx context.Context, treeID uuid.UUID, entityType string, entityID uuid.UUID, limit int) ([]revision.Row, error) {
	if f.listFn != nil {
		return f.listFn(ctx, treeID, entityType, entityID, limit)
	}
	return nil, errFakeUnexpected
}

// fakeTreeview реализует treeview.ServiceAPI; пустые результаты достаточны,
// чтобы проверить монтирование поиска и графа.
type fakeTreeview struct {
	searchFn func(ctx context.Context, userID, treeID uuid.UUID, query string, limit int) ([]treeview.Hit, error)
	graphFn  func(ctx context.Context, userID, treeID, centerID uuid.UUID, ancestorDepth, descendantDepth int) (treeview.Graph, error)
}

func (f *fakeTreeview) Search(ctx context.Context, userID, treeID uuid.UUID, query string, limit int) ([]treeview.Hit, error) {
	if f.searchFn != nil {
		return f.searchFn(ctx, userID, treeID, query, limit)
	}
	return nil, nil
}

func (f *fakeTreeview) Graph(ctx context.Context, userID, treeID, centerID uuid.UUID, ancestorDepth, descendantDepth int) (treeview.Graph, error) {
	if f.graphFn != nil {
		return f.graphFn(ctx, userID, treeID, centerID, ancestorDepth, descendantDepth)
	}
	return treeview.Graph{}, nil
}

// fakeArchive реализует archive.ServiceAPI. По умолчанию отдаёт пустой архив и
// нулевую статистику: этого достаточно, чтобы проверить монтирование маршрутов
// экспорта и импорта дерева.
type fakeArchive struct {
	exportFn func(ctx context.Context, userID, treeID uuid.UUID) (archive.Archive, error)
	importFn func(ctx context.Context, userID uuid.UUID, a archive.Archive) (trees.Tree, archive.ImportStats, error)
}

func (f *fakeArchive) Export(ctx context.Context, userID, treeID uuid.UUID) (archive.Archive, error) {
	if f.exportFn != nil {
		return f.exportFn(ctx, userID, treeID)
	}
	return archive.Archive{SchemaVersion: archive.FormatVersion}, nil
}

func (f *fakeArchive) Import(ctx context.Context, userID uuid.UUID, a archive.Archive) (trees.Tree, archive.ImportStats, error) {
	if f.importFn != nil {
		return f.importFn(ctx, userID, a)
	}
	return trees.Tree{}, archive.ImportStats{}, nil
}

// fakeExport реализует export.ServiceAPI. Пустая сцена — валидный документ для
// рендереров, поэтому фейк позволяет проверить оба маршрута SVG и PDF.
type fakeExport struct {
	buildFn func(ctx context.Context, userID, treeID, centerID uuid.UUID, up, down int) (export.Scene, error)
}

func (f *fakeExport) Build(ctx context.Context, userID, treeID, centerID uuid.UUID, up, down int) (export.Scene, error) {
	if f.buildFn != nil {
		return f.buildFn(ctx, userID, treeID, centerID, up, down)
	}
	return export.EmptyScene(), nil
}

// fakeInvitations реализует invitations.ServiceAPI; для маршрутизации
// достаточно того, что методы существуют.
type fakeInvitations struct{}

func (f *fakeInvitations) Create(context.Context, uuid.UUID, uuid.UUID, string, authz.Role) (string, invitations.Invitation, error) {
	return "", invitations.Invitation{}, errFakeUnexpected
}

func (f *fakeInvitations) List(context.Context, uuid.UUID, uuid.UUID) ([]invitations.Invitation, error) {
	return nil, errFakeUnexpected
}

func (f *fakeInvitations) Revoke(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeInvitations) Accept(context.Context, uuid.UUID, string) (trees.Tree, error) {
	return trees.Tree{}, errFakeUnexpected
}

// pingerFunc подменяет проверку зависимости в healthz.
type pingerFunc func(ctx context.Context) error

func (f pingerFunc) Ping(ctx context.Context) error { return f(ctx) }

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testConfig() *config.Config {
	return &config.Config{Env: "test", Port: 8080}
}

// testServices — фейковые сервисы для сборки роутера без PostgreSQL.
type testServices struct {
	auth        identity.AuthService
	trees       treeAccess
	invitations invitations.ServiceAPI
	persons     person.ServiceAPI
	family      family.ServiceAPI
	events      event.ServiceAPI
	sources     source.ServiceAPI
	assertions  assertion.ServiceAPI
	media       media.ServiceAPI
	places      place.ServiceAPI
	treeview    treeview.ServiceAPI
	archive     archive.ServiceAPI
	export      export.ServiceAPI
	history     revisionLister
}

func newTestRouter(s testServices) http.Handler {
	if s.trees == nil {
		s.trees = &fakeTrees{}
	}
	if s.invitations == nil {
		s.invitations = &fakeInvitations{}
	}
	if s.persons == nil {
		s.persons = &fakePersons{}
	}
	if s.family == nil {
		s.family = &fakeFamily{}
	}
	if s.events == nil {
		s.events = &fakeEvents{}
	}
	if s.sources == nil {
		s.sources = &fakeSources{}
	}
	if s.assertions == nil {
		s.assertions = &fakeAssertions{}
	}
	if s.media == nil {
		s.media = &fakeMedia{}
	}
	if s.places == nil {
		s.places = &fakePlaces{}
	}
	if s.treeview == nil {
		s.treeview = &fakeTreeview{}
	}
	if s.archive == nil {
		s.archive = &fakeArchive{}
	}
	if s.export == nil {
		s.export = &fakeExport{}
	}
	if s.history == nil {
		s.history = &fakeRevisions{}
	}
	return newRouter(testConfig(), quietLogger(), "test-version", nil, s.auth, s.trees,
		s.invitations, s.persons, s.family, s.events, s.sources, s.assertions, s.media,
		s.places, s.treeview, s.archive, s.export, s.history)
}

func perform(handler http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func decodeErrorBody(t *testing.T, rec *httptest.ResponseRecorder) httpx.ErrorResponse {
	t.Helper()
	var body httpx.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v; тело: %q", err, rec.Body.String())
	}
	return body
}

func TestNewRouterRequiresConfig(t *testing.T) {
	t.Parallel()

	if _, err := NewRouter(Deps{}); err == nil {
		t.Fatal("NewRouter без конфигурации вернул nil-ошибку")
	}
}

func TestHealthzPublic(t *testing.T) {
	t.Parallel()

	handler, err := NewRouter(Deps{
		Cfg:     testConfig(),
		Version: "test-version",
		Logger:  quietLogger(),
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	rec := perform(handler, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("статус /healthz без пула: получили %d, хотим %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ /healthz не JSON: %v", err)
	}
	if body.Status != "ok" || body.Version != "test-version" {
		t.Errorf("ответ /healthz: %+v", body)
	}
	if got := rec.Header().Get("Cache-Control"); got == "" {
		t.Error("healthz должен запрещать кэширование")
	}
}

func TestHealthzDegraded(t *testing.T) {
	t.Parallel()

	handler := newRouter(
		testConfig(), quietLogger(), "test-version",
		pingerFunc(func(context.Context) error { return errors.New("нет соединения") }),
		&fakeAuth{}, &fakeTrees{}, &fakeInvitations{}, &fakePersons{}, &fakeFamily{}, &fakeEvents{},
		&fakeSources{}, &fakeAssertions{}, &fakeMedia{}, &fakePlaces{},
		&fakeTreeview{}, &fakeArchive{}, &fakeExport{}, &fakeRevisions{},
	)

	rec := perform(handler, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("статус /healthz с недоступной базой: получили %d, хотим %d", rec.Code, http.StatusServiceUnavailable)
	}
	var body struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ /healthz не JSON: %v", err)
	}
	if body.Status != "unavailable" || body.Reason != "database" {
		t.Errorf("ответ /healthz: %+v", body)
	}
	if strings.Contains(rec.Body.String(), "нет соединения") {
		t.Errorf("healthz раскрывает причину сбоя базы: %s", rec.Body)
	}
}

func TestProtectedRoutesRequireSession(t *testing.T) {
	t.Parallel()

	handler, err := NewRouter(Deps{Cfg: testConfig(), Logger: quietLogger()})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	treeID := uuid.New()
	personID := uuid.New()
	unionID := uuid.New()
	eventID := uuid.New()
	repositoryID := uuid.New()
	sourceID := uuid.New()
	citationID := uuid.New()
	assertionID := uuid.New()
	mediaID := uuid.New()
	placeID := uuid.New()
	placeNameID := uuid.New()
	tests := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/trees"},
		{http.MethodPost, "/api/v1/trees"},
		{http.MethodGet, "/api/v1/trees/" + treeID.String()},
		{http.MethodPatch, "/api/v1/trees/" + treeID.String()},
		{http.MethodDelete, "/api/v1/trees/" + treeID.String()},
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/members"},
		// Ядро генеалогии M2: персоны и имена.
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/persons"},
		{http.MethodPost, "/api/v1/trees/" + treeID.String() + "/persons"},
		{http.MethodGet, "/api/v1/persons/" + personID.String()},
		{http.MethodPatch, "/api/v1/persons/" + personID.String()},
		{http.MethodDelete, "/api/v1/persons/" + personID.String()},
		{http.MethodGet, "/api/v1/persons/" + personID.String() + "/names"},
		{http.MethodPost, "/api/v1/persons/" + personID.String() + "/names"},
		{http.MethodPatch, "/api/v1/names/" + personID.String()},
		{http.MethodDelete, "/api/v1/names/" + personID.String()},
		// Семья: союзы, партнёры и связи родитель–ребёнок.
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/family-unions"},
		{http.MethodPost, "/api/v1/trees/" + treeID.String() + "/family-unions"},
		{http.MethodGet, "/api/v1/family-unions/" + unionID.String()},
		{http.MethodPatch, "/api/v1/family-unions/" + unionID.String()},
		{http.MethodDelete, "/api/v1/family-unions/" + unionID.String()},
		{http.MethodPost, "/api/v1/family-unions/" + unionID.String() + "/partners"},
		{http.MethodDelete, "/api/v1/family-unions/" + unionID.String() + "/partners/" + personID.String()},
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/parent-child-links"},
		{http.MethodPost, "/api/v1/trees/" + treeID.String() + "/parent-child-links"},
		{http.MethodDelete, "/api/v1/parent-child-links/" + personID.String()},
		// События и участники.
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/events"},
		{http.MethodPost, "/api/v1/trees/" + treeID.String() + "/events"},
		{http.MethodGet, "/api/v1/events/" + eventID.String()},
		{http.MethodPatch, "/api/v1/events/" + eventID.String()},
		{http.MethodDelete, "/api/v1/events/" + eventID.String()},
		{http.MethodPost, "/api/v1/events/" + eventID.String() + "/participants"},
		{http.MethodDelete, "/api/v1/events/" + eventID.String() + "/participants"},
		// Исследовательский слой Phase 2: архивы и источники.
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/repositories"},
		{http.MethodPost, "/api/v1/trees/" + treeID.String() + "/repositories"},
		{http.MethodGet, "/api/v1/repositories/" + repositoryID.String()},
		{http.MethodPatch, "/api/v1/repositories/" + repositoryID.String()},
		{http.MethodDelete, "/api/v1/repositories/" + repositoryID.String()},
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/sources"},
		{http.MethodPost, "/api/v1/trees/" + treeID.String() + "/sources"},
		{http.MethodGet, "/api/v1/sources/" + sourceID.String()},
		{http.MethodPatch, "/api/v1/sources/" + sourceID.String()},
		{http.MethodDelete, "/api/v1/sources/" + sourceID.String()},
		{http.MethodGet, "/api/v1/sources/" + sourceID.String() + "/citations"},
		{http.MethodPost, "/api/v1/sources/" + sourceID.String() + "/citations"},
		{http.MethodGet, "/api/v1/citations/" + citationID.String()},
		{http.MethodPatch, "/api/v1/citations/" + citationID.String()},
		{http.MethodDelete, "/api/v1/citations/" + citationID.String()},
		// Утверждения и доказательства.
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/assertions"},
		{http.MethodPost, "/api/v1/trees/" + treeID.String() + "/assertions"},
		{http.MethodGet, "/api/v1/assertions/" + assertionID.String()},
		{http.MethodPatch, "/api/v1/assertions/" + assertionID.String()},
		{http.MethodDelete, "/api/v1/assertions/" + assertionID.String()},
		{http.MethodGet, "/api/v1/assertions/" + assertionID.String() + "/evidence"},
		{http.MethodPost, "/api/v1/assertions/" + assertionID.String() + "/evidence"},
		{http.MethodDelete, "/api/v1/assertions/" + assertionID.String() + "/evidence/" + citationID.String() + "?direction=supports"},
		// Медиа: список, загрузка, карточка, оригинал и привязки.
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/media"},
		{http.MethodPost, "/api/v1/trees/" + treeID.String() + "/media"},
		{http.MethodGet, "/api/v1/media/" + mediaID.String()},
		{http.MethodDelete, "/api/v1/media/" + mediaID.String()},
		{http.MethodGet, "/api/v1/media/" + mediaID.String() + "/content"},
		{http.MethodPost, "/api/v1/media/" + mediaID.String() + "/links"},
		{http.MethodDelete, "/api/v1/media/" + mediaID.String() + "/links"},
		// Места, исторические названия и карта.
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/places"},
		{http.MethodPost, "/api/v1/trees/" + treeID.String() + "/places"},
		{http.MethodGet, "/api/v1/places/" + placeID.String()},
		{http.MethodPatch, "/api/v1/places/" + placeID.String()},
		{http.MethodDelete, "/api/v1/places/" + placeID.String()},
		{http.MethodGet, "/api/v1/places/" + placeID.String() + "/names"},
		{http.MethodPost, "/api/v1/places/" + placeID.String() + "/names"},
		{http.MethodPatch, "/api/v1/place-names/" + placeNameID.String()},
		{http.MethodDelete, "/api/v1/place-names/" + placeNameID.String()},
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/map"},
		// Поиск, граф и история изменений.
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/search?q=иван"},
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/graph?centerPersonId=" + personID.String()},
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/revisions?entityType=person&entityId=" + personID.String()},
		// Резервное копирование и экспорт сцены дерева.
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/export"},
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/export.svg?centerPersonId=" + personID.String()},
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/export.pdf?centerPersonId=" + personID.String()},
		{http.MethodPost, "/api/v1/trees/import"},
		{http.MethodGet, "/api/v1/users/me"},
		{http.MethodGet, "/api/v1/unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			t.Parallel()

			rec := perform(handler, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusUnauthorized, rec.Body)
			}
			if got := decodeErrorBody(t, rec).Error.Code; got != codeUnauthorized {
				t.Errorf("код ошибки: получили %q, хотим %q", got, codeUnauthorized)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
				t.Errorf("Content-Type: получили %q, хотим JSON", ct)
			}
		})
	}
}

func TestPublicAuthRoutes(t *testing.T) {
	t.Parallel()

	handler, err := NewRouter(Deps{Cfg: testConfig(), Logger: quietLogger()})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// Публичный маршрут не должен требовать сессии: нечитаемое тело — 400 от
	// обработчика, а не 401 от middleware.
	for _, path := range []string{"/api/v1/auth/register", "/api/v1/auth/login"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{"))
		rec := perform(handler, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: статус %d, хотим %d; тело: %s", path, rec.Code, http.StatusBadRequest, rec.Body)
		}
		if got := decodeErrorBody(t, rec).Error.Code; got != "bad_request" {
			t.Errorf("%s: код ошибки %q, хотим bad_request", path, got)
		}
	}

	// Выход терпит отсутствие сессии: 204 и удаление cookie.
	rec := perform(handler, httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout без сессии: статус %d, хотим %d", rec.Code, http.StatusNoContent)
	}
	cookies := rec.Result().Cookies()
	found := false
	for _, cookie := range cookies {
		if cookie.Name == identity.SessionCookieName {
			found = true
			if cookie.Value != "" || cookie.MaxAge >= 0 {
				t.Errorf("cookie сессии не удалена: value=%q maxAge=%d", cookie.Value, cookie.MaxAge)
			}
		}
	}
	if !found {
		t.Error("logout не выставил удаление cookie сессии")
	}
}

func TestAuthMiddleware(t *testing.T) {
	t.Parallel()

	const token = "session-token-value"

	t.Run("пропускает пользователя", func(t *testing.T) {
		t.Parallel()

		userID := uuid.New()
		var gotToken string
		getUser := func(_ context.Context, got string) (identity.User, error) {
			gotToken = got
			return identity.User{ID: userID}, nil
		}

		called := false
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			got, ok := authz.UserIDFrom(r.Context())
			if !ok || got != userID {
				t.Errorf("пользователь в контексте: получили %v, ok=%v; хотим %v", got, ok, userID)
			}
			w.WriteHeader(http.StatusNoContent)
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
		rec := perform(authMiddleware(next, getUser), req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusNoContent)
		}
		if !called {
			t.Error("middleware не пропустил запрос к обработчику")
		}
		if gotToken != token {
			t.Errorf("токен в getUser: получили %q, хотим %q", gotToken, token)
		}
	})

	t.Run("нет cookie", func(t *testing.T) {
		t.Parallel()

		called := false
		getUser := func(context.Context, string) (identity.User, error) {
			called = true
			return identity.User{}, nil
		}
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("обработчик не должен вызываться без сессии")
		})

		rec := perform(authMiddleware(next, getUser), httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusUnauthorized)
		}
		if called {
			t.Error("без cookie проверять токен нечего")
		}
		if got := decodeErrorBody(t, rec).Error.Code; got != codeUnauthorized {
			t.Errorf("код ошибки: получили %q, хотим %q", got, codeUnauthorized)
		}
	})

	t.Run("сессия недействительна", func(t *testing.T) {
		t.Parallel()

		getUser := func(context.Context, string) (identity.User, error) {
			return identity.User{}, identity.ErrUnauthorized
		}
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("обработчик не должен вызываться с недействительной сессией")
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
		rec := perform(authMiddleware(next, getUser), req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusUnauthorized)
		}
		if got := decodeErrorBody(t, rec).Error.Code; got != codeUnauthorized {
			t.Errorf("код ошибки: получили %q, хотим %q", got, codeUnauthorized)
		}
	})

	t.Run("ошибка проверки сессии", func(t *testing.T) {
		t.Parallel()

		getUser := func(context.Context, string) (identity.User, error) {
			return identity.User{}, errors.New("dial tcp 127.0.0.1:5432: connect: connection refused")
		}
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("обработчик не должен вызываться при сбое проверки сессии")
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
		rec := perform(authMiddleware(next, getUser), req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusInternalServerError)
		}
		if got := decodeErrorBody(t, rec).Error.Code; got != codeInternal {
			t.Errorf("код ошибки: получили %q, хотим %q", got, codeInternal)
		}
		if strings.Contains(rec.Body.String(), "127.0.0.1") {
			t.Errorf("ответ раскрывает адрес базы: %s", rec.Body)
		}
	})

	t.Run("пользователь без идентификатора", func(t *testing.T) {
		t.Parallel()

		getUser := func(context.Context, string) (identity.User, error) {
			return identity.User{}, nil
		}
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("обработчик не должен вызываться без идентификатора пользователя")
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
		rec := perform(authMiddleware(next, getUser), req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusUnauthorized)
		}
	})
}

func TestAuthenticatedTreesRoute(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	treeID := uuid.New()

	var gotUserID uuid.UUID
	treeService := &fakeTrees{listFn: func(_ context.Context, id uuid.UUID) ([]trees.Tree, error) {
		gotUserID = id
		return []trees.Tree{{
			ID:          treeID,
			Name:        "Романовы",
			OwnerUserID: userID,
			Visibility:  "private",
		}}, nil
	}}
	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return identity.User{ID: userID, Email: "ivan@example.com"}, nil
	}}

	handler := newTestRouter(testServices{auth: auth, trees: treeService})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil)
	req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
	rec := perform(handler, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusOK, rec.Body)
	}
	if gotUserID != userID {
		t.Errorf("пользователь в сервисе: получили %v, хотим %v", gotUserID, userID)
	}
	var body struct {
		Trees []struct {
			ID   uuid.UUID `json:"id"`
			Name string    `json:"name"`
		} `json:"trees"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if len(body.Trees) != 1 || body.Trees[0].ID != treeID || body.Trees[0].Name != "Романовы" {
		t.Errorf("деревья в ответе: %+v", body.Trees)
	}
}

// TestLoginCookieFlags проверяет, что флаг Secure у cookie сессии включается
// только при APP_ENV=prod: это решение о конфигурации принимает роутер.
func TestLoginCookieFlags(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	newAuth := func() *fakeAuth {
		return &fakeAuth{
			authenticateFn: func(context.Context, string, string) (identity.User, error) {
				return identity.User{ID: userID, Email: "ivan@example.com"}, nil
			},
			createSessionFn: func(context.Context, uuid.UUID) (string, time.Time, error) {
				return "session-token-value", time.Now().Add(time.Hour), nil
			},
		}
	}

	tests := []struct {
		env        string
		wantSecure bool
	}{
		{"prod", true},
		{"test", false},
		{"dev", false},
	}
	for _, tt := range tests {
		t.Run(tt.env, func(t *testing.T) {
			t.Parallel()

			handler := newRouter(&config.Config{Env: tt.env}, quietLogger(), "test-version", nil, newAuth(),
				&fakeTrees{}, &fakeInvitations{}, &fakePersons{}, &fakeFamily{}, &fakeEvents{},
				&fakeSources{}, &fakeAssertions{}, &fakeMedia{}, &fakePlaces{},
				&fakeTreeview{}, &fakeArchive{}, &fakeExport{}, &fakeRevisions{})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
				strings.NewReader(`{"email":"ivan@example.com","password":"correct horse battery staple"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := perform(handler, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusOK, rec.Body)
			}
			var sessionCookie *http.Cookie
			for _, cookie := range rec.Result().Cookies() {
				if cookie.Name == identity.SessionCookieName {
					sessionCookie = cookie
				}
			}
			if sessionCookie == nil {
				t.Fatal("успешный вход не поставил cookie сессии")
			}
			if sessionCookie.Secure != tt.wantSecure {
				t.Errorf("Secure: получили %v, хотим %v", sessionCookie.Secure, tt.wantSecure)
			}
			if !sessionCookie.HttpOnly {
				t.Error("cookie сессии должен быть HttpOnly")
			}
			if sessionCookie.SameSite != http.SameSiteLaxMode {
				t.Errorf("SameSite: получили %v, хотим Lax", sessionCookie.SameSite)
			}
			if sessionCookie.Path != "/" {
				t.Errorf("Path: получили %q, хотим /", sessionCookie.Path)
			}
		})
	}
}

func TestAuthenticatedMeRoute(t *testing.T) {
	t.Parallel()

	user := identity.User{
		ID:          uuid.New(),
		Email:       "ivan@example.com",
		DisplayName: "Иван",
		CreatedAt:   time.Now().UTC(),
	}
	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return user, nil
	}}

	handler := newTestRouter(testServices{auth: auth})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/users/me", nil)
	req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
	rec := perform(handler, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusOK, rec.Body)
	}
	var body struct {
		ID    uuid.UUID `json:"id"`
		Email string    `json:"email"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.ID != user.ID || body.Email != user.Email {
		t.Errorf("пользователь в ответе: %+v", body)
	}
}

func TestInvitationsRoutesMounted(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return identity.User{ID: userID}, nil
	}}
	handler := newTestRouter(testServices{auth: auth})

	treeID := uuid.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/trees/"+treeID.String()+"/invitations", http.NoBody)
	req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
	rec := perform(handler, req)

	// Пустое тело отсекает сам обработчик приглашений: 400, а не 404 —
	// значит маршрут смонтирован под защищённым префиксом.
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("статус: получили %d, хотим %d (тело: %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

// TestM2RoutesMounted проверяет, что доменные маршруты M2 смонтированы под
// защищённой частью: с действующей сессией их обрабатывает доменный handler, а
// не 404 запасного маршрута. Без смонтированного обработчика запрос всё равно
// получил бы 401 от middleware — поэтому проверка идёт с сессией.
func TestM2RoutesMounted(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	treeID := uuid.New()
	personID := uuid.New()
	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return identity.User{ID: userID}, nil
	}}
	handler := newTestRouter(testServices{
		auth: auth,
		trees: &fakeTrees{roleOfFn: func(context.Context, uuid.UUID, uuid.UUID) (authz.Role, error) {
			return authz.RoleViewer, nil
		}},
		history: &fakeRevisions{listFn: func(context.Context, uuid.UUID, string, uuid.UUID, int) ([]revision.Row, error) {
			return nil, nil
		}},
	})

	paths := []string{
		"/api/v1/trees/" + treeID.String() + "/persons",
		"/api/v1/trees/" + treeID.String() + "/family-unions",
		"/api/v1/trees/" + treeID.String() + "/parent-child-links",
		"/api/v1/trees/" + treeID.String() + "/events",
		"/api/v1/trees/" + treeID.String() + "/search?q=иван",
		"/api/v1/trees/" + treeID.String() + "/graph?centerPersonId=" + personID.String(),
		"/api/v1/trees/" + treeID.String() + "/revisions?entityType=person&entityId=" + personID.String(),
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
			rec := perform(handler, req)

			if rec.Code == http.StatusNotFound {
				t.Fatalf("маршрут не смонтирован: 404 (тело: %s)", rec.Body)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("статус: получили %d, хотим %d (тело: %s)", rec.Code, http.StatusOK, rec.Body)
			}
		})
	}
}

// TestResearchRoutesMounted проверяет, что маршруты исследовательского слоя
// Phase 2 смонтированы под защищённой частью: с действующей сессией списки
// обрабатывает доменный handler, а не 404 запасного маршрута. Без сессии те же
// маршруты дают 401 в TestProtectedRoutesRequireSession.
func TestResearchRoutesMounted(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	treeID := uuid.New()
	sourceID := uuid.New()

	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return identity.User{ID: userID}, nil
	}}
	handler := newTestRouter(testServices{auth: auth})

	paths := []string{
		"/api/v1/trees/" + treeID.String() + "/repositories",
		"/api/v1/trees/" + treeID.String() + "/sources",
		"/api/v1/sources/" + sourceID.String() + "/citations",
		"/api/v1/trees/" + treeID.String() + "/assertions",
		"/api/v1/trees/" + treeID.String() + "/media",
		"/api/v1/trees/" + treeID.String() + "/places",
		"/api/v1/trees/" + treeID.String() + "/map",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
			rec := perform(handler, req)

			if rec.Code == http.StatusNotFound {
				t.Fatalf("маршрут не смонтирован: 404 (тело: %s)", rec.Body)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("статус: получили %d, хотим %d (тело: %s)", rec.Code, http.StatusOK, rec.Body)
			}
		})
	}
}

// TestMediaUploadWithoutStorage проверяет сборку без базы и без хранилища:
// media.NewService(nil, nil, nil, nil) — та же форма сервиса, что получает
// NewRouter при Deps.Media == nil. Загрузка не паникует на nil-хранилище, а
// возвращает ошибку, которую HTTP-слой переводит в 500 internal_error. С
// настоящей базой и настоящим хранилищем этот путь покрыт интеграционными
// тестами пакета media (media_db_test.go).
func TestMediaUploadWithoutStorage(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	treeID := uuid.New()

	service := media.NewService(nil, nil, nil, nil)
	if _, _, err := service.Upload(context.Background(), userID, treeID,
		media.UploadInput{OriginalName: "scan.pdf"}, strings.NewReader("%PDF-1.7")); err == nil {
		t.Fatal("Upload без базы и хранилища вернул nil-ошибку")
	}

	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return identity.User{ID: userID}, nil
	}}
	handler := newTestRouter(testServices{auth: auth, media: service})

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "scan.pdf")
	if err != nil {
		t.Fatalf("multipart: %v", err)
	}
	if _, err := part.Write([]byte("%PDF-1.7")); err != nil {
		t.Fatalf("multipart: записать файл: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("multipart: закрыть: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/trees/"+treeID.String()+"/media", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
	rec := perform(handler, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("статус: получили %d, хотим %d (тело: %s)",
			rec.Code, http.StatusInternalServerError, rec.Body)
	}
	if got := decodeErrorBody(t, rec).Error.Code; got != codeInternal {
		t.Errorf("код ошибки: получили %q, хотим %q", got, codeInternal)
	}
}

// TestArchiveExportRoutesMounted проверяет маршруты резервного копирования и
// экспорта сцены: с действующей сессией запрос доходит до доменного handler, а
// не до 404, и сервисы получают пользователя из сессии и дерево из пути. Без
// сессии те же маршруты дают 401 в TestProtectedRoutesRequireSession.
func TestArchiveExportRoutesMounted(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	treeID := uuid.New()
	centerID := uuid.New()

	var (
		gotArchiveUser, gotArchiveTree uuid.UUID
		gotImportUser                  uuid.UUID
		gotExportUser, gotExportTree   uuid.UUID
		gotExportCenter                uuid.UUID
		gotUp, gotDown                 int
	)

	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return identity.User{ID: userID}, nil
	}}
	handler := newTestRouter(testServices{
		auth: auth,
		archive: &fakeArchive{
			exportFn: func(_ context.Context, user, tree uuid.UUID) (archive.Archive, error) {
				gotArchiveUser, gotArchiveTree = user, tree
				return archive.Archive{SchemaVersion: archive.FormatVersion}, nil
			},
			importFn: func(_ context.Context, user uuid.UUID, _ archive.Archive) (trees.Tree, archive.ImportStats, error) {
				gotImportUser = user
				return trees.Tree{
						ID:          uuid.New(),
						Name:        "Романовы (копия)",
						OwnerUserID: user,
						Visibility:  "private",
					},
					archive.ImportStats{Persons: 3}, nil
			},
		},
		export: &fakeExport{
			buildFn: func(_ context.Context, user, tree, center uuid.UUID, up, down int) (export.Scene, error) {
				gotExportUser, gotExportTree, gotExportCenter = user, tree, center
				gotUp, gotDown = up, down
				return export.EmptyScene(), nil
			},
		},
	})

	withSession := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
		return perform(handler, req)
	}

	t.Run("экспорт архива", func(t *testing.T) {
		rec := withSession(http.MethodGet, "/api/v1/trees/"+treeID.String()+"/export", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим %d (тело: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "linorian-tree-"+treeID.String()+".json") {
			t.Errorf("Content-Disposition: получили %q, хотим вложение с id дерева", got)
		}
		if gotArchiveUser != userID || gotArchiveTree != treeID {
			t.Errorf("Export: получили user=%v tree=%v, хотим user=%v tree=%v",
				gotArchiveUser, gotArchiveTree, userID, treeID)
		}
	})

	t.Run("импорт архива", func(t *testing.T) {
		rec := withSession(http.MethodPost, "/api/v1/trees/import", `{"schemaVersion":1}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("статус: получили %d, хотим %d (тело: %s)", rec.Code, http.StatusCreated, rec.Body)
		}
		if gotImportUser != userID {
			t.Errorf("Import: получили user=%v, хотим %v", gotImportUser, userID)
		}
		var body struct {
			Tree struct {
				Name string `json:"name"`
			} `json:"tree"`
			Imported archive.ImportStats `json:"imported"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v; тело: %q", err, rec.Body.String())
		}
		if body.Tree.Name != "Романовы (копия)" || body.Imported.Persons != 3 {
			t.Errorf("ответ импорта: %+v", body)
		}
	})

	exportTests := []struct {
		name     string
		path     string
		up, down int
		mime     string
		contains string
		prefix   string
	}{
		{
			name:     "SVG",
			path:     "/api/v1/trees/" + treeID.String() + "/export.svg?centerPersonId=" + centerID.String() + "&ancestorDepth=1&descendantDepth=3",
			up:       1,
			down:     3,
			mime:     "image/svg+xml",
			contains: "<svg",
		},
		{
			name:   "PDF",
			path:   "/api/v1/trees/" + treeID.String() + "/export.pdf?centerPersonId=" + centerID.String(),
			up:     2,
			down:   2,
			mime:   "application/pdf",
			prefix: "%PDF",
		},
	}
	for _, tt := range exportTests {
		t.Run("экспорт сцены "+tt.name, func(t *testing.T) {
			rec := withSession(http.MethodGet, tt.path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("статус: получили %d, хотим %d (тело: %s)", rec.Code, http.StatusOK, rec.Body)
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, tt.mime) {
				t.Errorf("Content-Type: получили %q, хотим %q", got, tt.mime)
			}
			if tt.prefix != "" && !strings.HasPrefix(rec.Body.String(), tt.prefix) {
				t.Errorf("тело не начинается с %q: %.16q", tt.prefix, rec.Body.String())
			}
			if tt.contains != "" && !strings.Contains(rec.Body.String(), tt.contains) {
				t.Errorf("тело не содержит %q", tt.contains)
			}
			if gotExportUser != userID || gotExportTree != treeID || gotExportCenter != centerID {
				t.Errorf("Build: получили user=%v tree=%v center=%v, хотим user=%v tree=%v center=%v",
					gotExportUser, gotExportTree, gotExportCenter, userID, treeID, centerID)
			}
			if gotUp != tt.up || gotDown != tt.down {
				t.Errorf("глубины: получили %d/%d, хотим %d/%d", gotUp, gotDown, tt.up, tt.down)
			}
		})
	}
}

// TestRevisionsRoute проверяет историю изменений: участие в дереве через
// trees.RoleOf, чтение журнала и форму ответа.
func TestRevisionsRoute(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	treeID := uuid.New()
	personID := uuid.New()
	createdAt := time.Date(2026, 12, 9, 10, 30, 0, 0, time.UTC)

	rows := []revision.Row{
		{
			ID:         2,
			TreeID:     treeID,
			ActorID:    &userID,
			EntityType: "person",
			EntityID:   personID,
			Action:     revision.ActionUpdate,
			Before:     json.RawMessage(`{"sex":"male"}`),
			After:      json.RawMessage(`{"sex":"female"}`),
			CreatedAt:  createdAt,
		},
		{
			ID:         1,
			TreeID:     treeID,
			EntityType: "person",
			EntityID:   personID,
			Action:     revision.ActionCreate,
			Before:     json.RawMessage(`null`),
			After:      json.RawMessage(`{"sex":"male"}`),
			CreatedAt:  createdAt.Add(-time.Hour),
		},
	}

	var (
		roleUserID, roleTreeID uuid.UUID
		gotEntityType          string
		gotEntityID            uuid.UUID
		gotHistoryTree         uuid.UUID
	)
	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return identity.User{ID: userID}, nil
	}}
	handler := newTestRouter(testServices{
		auth: auth,
		trees: &fakeTrees{roleOfFn: func(_ context.Context, userID, treeID uuid.UUID) (authz.Role, error) {
			roleUserID, roleTreeID = userID, treeID
			return authz.RoleViewer, nil
		}},
		history: &fakeRevisions{listFn: func(_ context.Context, treeID uuid.UUID, entityType string, entityID uuid.UUID, _ int) ([]revision.Row, error) {
			gotHistoryTree, gotEntityType, gotEntityID = treeID, entityType, entityID
			return rows, nil
		}},
	})

	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/trees/"+treeID.String()+"/revisions?entityType=person&entityId="+personID.String(), nil)
	req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
	rec := perform(handler, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим %d (тело: %s)", rec.Code, http.StatusOK, rec.Body)
	}
	if roleUserID != userID || roleTreeID != treeID {
		t.Errorf("RoleOf: получили user=%v tree=%v, хотим user=%v tree=%v", roleUserID, roleTreeID, userID, treeID)
	}
	if gotHistoryTree != treeID || gotEntityType != "person" || gotEntityID != personID {
		t.Errorf("List: получили tree=%v type=%q id=%v", gotHistoryTree, gotEntityType, gotEntityID)
	}

	var body struct {
		Revisions []struct {
			ID         int64           `json:"id"`
			EntityType string          `json:"entityType"`
			EntityID   uuid.UUID       `json:"entityId"`
			Action     string          `json:"action"`
			Before     json.RawMessage `json:"before"`
			After      json.RawMessage `json:"after"`
			CreatedAt  time.Time       `json:"createdAt"`
			ActorID    *uuid.UUID      `json:"actorId"`
		} `json:"revisions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v; тело: %q", err, rec.Body.String())
	}
	if len(body.Revisions) != 2 {
		t.Fatalf("строк истории: получили %d, хотим 2; тело: %s", len(body.Revisions), rec.Body)
	}
	first := body.Revisions[0]
	if first.ID != 2 || first.EntityType != "person" || first.EntityID != personID ||
		first.Action != revision.ActionUpdate || first.ActorID == nil || *first.ActorID != userID ||
		!first.CreatedAt.Equal(createdAt) {
		t.Errorf("первая строка истории: %+v", first)
	}
	if string(first.Before) != `{"sex":"male"}` || string(first.After) != `{"sex":"female"}` {
		t.Errorf("before/after: %s / %s", first.Before, first.After)
	}
	if body.Revisions[1].ActorID != nil {
		t.Errorf("actorId без актора должен быть null: %+v", body.Revisions[1])
	}

	t.Run("параметры обязательны", func(t *testing.T) {
		t.Parallel()

		for _, path := range []string{
			"/api/v1/trees/" + treeID.String() + "/revisions",
			"/api/v1/trees/" + treeID.String() + "/revisions?entityType=person",
			"/api/v1/trees/" + treeID.String() + "/revisions?entityType=person&entityId=не-uuid",
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
			rec := perform(handler, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s: статус %d, хотим %d (тело: %s)", path, rec.Code, http.StatusBadRequest, rec.Body)
			}
			if got := decodeErrorBody(t, rec).Error.Code; got != codeValidation {
				t.Errorf("%s: код ошибки %q, хотим %q", path, got, codeValidation)
			}
		}
	})
}

// TestRevisionsRouteAccess проверяет границы доступа истории: чужое дерево —
// 404 (существование не раскрывается), сбой журнала — 500 без подробностей.
func TestRevisionsRouteAccess(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	treeID := uuid.New()
	entityID := uuid.New()
	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return identity.User{ID: userID}, nil
	}}
	path := "/api/v1/trees/" + treeID.String() + "/revisions?entityType=person&entityId=" + entityID.String()

	newRequest := func() *http.Request {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
		return req
	}

	t.Run("чужое дерево", func(t *testing.T) {
		t.Parallel()

		handler := newTestRouter(testServices{
			auth: auth,
			trees: &fakeTrees{roleOfFn: func(context.Context, uuid.UUID, uuid.UUID) (authz.Role, error) {
				return "", trees.ErrNotFound
			}},
		})
		rec := perform(handler, newRequest())
		if rec.Code != http.StatusNotFound {
			t.Fatalf("статус: получили %d, хотим %d (тело: %s)", rec.Code, http.StatusNotFound, rec.Body)
		}
		if got := decodeErrorBody(t, rec).Error.Code; got != codeNotFound {
			t.Errorf("код ошибки: получили %q, хотим %q", got, codeNotFound)
		}
	})

	t.Run("сбой журнала", func(t *testing.T) {
		t.Parallel()

		handler := newTestRouter(testServices{
			auth: auth,
			trees: &fakeTrees{roleOfFn: func(context.Context, uuid.UUID, uuid.UUID) (authz.Role, error) {
				return authz.RoleEditor, nil
			}},
			history: &fakeRevisions{listFn: func(context.Context, uuid.UUID, string, uuid.UUID, int) ([]revision.Row, error) {
				return nil, errors.New("dial tcp 127.0.0.1:5432: connection refused")
			}},
		})
		rec := perform(handler, newRequest())
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("статус: получили %d, хотим %d (тело: %s)", rec.Code, http.StatusInternalServerError, rec.Body)
		}
		if got := decodeErrorBody(t, rec).Error.Code; got != codeInternal {
			t.Errorf("код ошибки: получили %q, хотим %q", got, codeInternal)
		}
		if strings.Contains(rec.Body.String(), "127.0.0.1") {
			t.Errorf("ответ раскрывает адрес базы: %s", rec.Body)
		}
	})
}
