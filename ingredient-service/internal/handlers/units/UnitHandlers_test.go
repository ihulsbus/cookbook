package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"ingredient-service/internal/services/inuse"
	"ingredient-service/internal/services/invalid"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	"github.com/stretchr/testify/assert"
)

// testUser makes every change.
var testUser = uuid.New()

type UnitServiceMock struct {
}

var (
	units []m.UnitDTO
	unit  m.UnitDTO = m.UnitDTO{
		ID:        uuid.New(),
		FullName:  "Fluid Ounce",
		ShortName: "fl oz",
	}
)

func (s *UnitServiceMock) FindAll(pagination m.PaginationRequest) (m.PaginatedResponse[m.UnitDTO], error) {
	switch unit.FullName {
	case "findall":
		units = append(units, unit)
		return m.PaginatedResponse[m.UnitDTO]{
			Data:       units,
			Pagination: m.NewPaginationMetadata(pagination.Page, pagination.Limit, int64(len(units))),
		}, nil
	default:
		return m.PaginatedResponse[m.UnitDTO]{}, errors.New("error")
	}
}

func (s *UnitServiceMock) FindSingle(unitDTO m.UnitDTO) (m.UnitDTO, error) {
	switch unit.FullName {
	case "find":
		return unit, nil
	case "notfound":
		return m.UnitDTO{}, errors.New("not found")
	default:
		return m.UnitDTO{}, errors.New("error")
	}
}

func (s *UnitServiceMock) Create(unitDTO m.UnitDTO, by uuid.UUID) (m.UnitDTO, error) {
	switch unitDTO.FullName {
	case "create":
		return unit, nil
	default:
		return unit, errors.New("error")
	}
}

func (s *UnitServiceMock) Update(unitDTO m.UnitDTO, by uuid.UUID) (m.UnitDTO, error) {
	switch unitDTO.FullName {
	case "update":
		return unit, nil
	case "invalid":
		return m.UnitDTO{}, invalid.Error("name or abbreviation is empty")
	case "notfound":
		return m.UnitDTO{}, errors.New("not found")
	case "duplicate":
		return m.UnitDTO{}, errors.New("duplicate")
	default:
		return unit, errors.New("error")
	}
}

func (s *UnitServiceMock) Delete(unitDTO m.UnitDTO, by uuid.UUID) error {
	switch unit.FullName {
	case "delete":
		return nil
	case "inuse":
		return &inuse.Error{Entity: "unit", RecipeCount: 2}
	default:
		return errors.New("error")
	}
}

type LoggerInterfaceMock struct{}

func (l *LoggerInterfaceMock) Debugf(format string, args ...interface{}) {}
func (l *LoggerInterfaceMock) Warnf(format string, args ...interface{})  {}
func (l *LoggerInterfaceMock) Infof(format string, args ...interface{})  {}
func (l *LoggerInterfaceMock) Errorf(format string, args ...interface{}) {}

func TestUnitGetAll_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	units = nil
	units = append(units, unit)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	unit.FullName = "findall"

	req := httptest.NewRequest("GET", "http://example.com/api/v2/units", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.GetAll(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	pagination := m.NewPaginationMetadata(1, 25, int64(len(units)))
	expectedBody, _ := json.Marshal(m.PaginatedResponse[m.UnitDTO]{Data: units, Pagination: pagination})

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, expectedBody, body)
}

func TestUnitGetAll_Err(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	unit.FullName = "error"

	req := httptest.NewRequest("GET", "http://example.com/api/v2/units", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.GetAll(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Equal(t, `{"error":"error"}`, string(body))
}

func TestUnitGet_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	unit.FullName = "find"

	req := httptest.NewRequest("GET", "http://example.com/api/v2/unit/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: unit.ID.String()},
	}

	h.GetSingle(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	expectedBody, _ := json.Marshal(unit)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, expectedBody, body)
}

func TestUnitGet_IDErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	unit.FullName = "find"

	req := httptest.NewRequest("GET", "http://example.com/api/v2/unit/", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.GetSingle(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, `{"error":"invalid unit ID"}`, string(body))
}

func TestUnitGet_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	unit.FullName = "notfound"

	req := httptest.NewRequest("GET", "http://example.com/api/v2/unit/0", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: unit.ID.String()},
	}

	h.GetSingle(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assert.Equal(t, `{"error":"no unit found"}`, string(body))
}

func TestUnitGet_FindErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	unit.FullName = "error"

	req := httptest.NewRequest("GET", "http://example.com/api/v2/unit/0", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: unit.ID.String()},
	}

	h.GetSingle(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Equal(t, `{"error":"error"}`, string(body))
}

func TestUnitCreate_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	createUnit := m.UnitDTO{
		FullName: "create",
	}
	reqBody, _ := json.Marshal(createUnit)

	req := httptest.NewRequest("POST", "http://example.com/api/v2/unit", bytes.NewReader(reqBody))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
	c.Request = req

	h.Create(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)
	assertBody, _ := json.Marshal(unit)

	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, assertBody, body)
}

func TestUnitCreate_UnmarshallErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	req := httptest.NewRequest("POST", "http://example.com/api/v2/unit", bytes.NewReader([]byte{}))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
	c.Request = req

	h.Create(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, `{"error":"unexpected JSON input"}`, string(body))
}

func TestUnitCreate_CreateErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	createRecipe := m.UnitDTO{
		FullName: "error",
	}
	reqBody, _ := json.Marshal(createRecipe)

	req := httptest.NewRequest("POST", "http://example.com/api/v2/unit", bytes.NewReader(reqBody))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
	c.Request = req

	h.Create(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Equal(t, `{"error":"error"}`, string(body))
}

func TestUnitUpdate_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	unit.FullName = "update"
	reqBody, _ := json.Marshal(unit)

	req := httptest.NewRequest("PUT", "http://example.com/api/v2/unit/1", bytes.NewReader(reqBody))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: unit.ID.String()},
	}

	h.Update(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, reqBody, body)
}

func TestUnitUpdate_UnmarshalErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	req := httptest.NewRequest("PUT", "http://example.com/api/v2/unit/1", bytes.NewReader([]byte{}))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: unit.ID.String()},
	}

	h.Update(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, `{"error":"EOF"}`, string(body))
}

func TestUnitUpdate_IDRequiredErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	reqBody, _ := json.Marshal(unit)

	req := httptest.NewRequest("PUT", "http://example.com/api/v2/unit/1", bytes.NewReader(reqBody))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
	c.Request = req

	h.Update(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, `{"error":"invalid unit ID"}`, string(body))
}

func TestUnitUpdate_UpdateErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	unit.FullName = "fail"
	reqBody, _ := json.Marshal(unit)

	req := httptest.NewRequest("PUT", "http://example.com/api/v2/unit/1", bytes.NewReader(reqBody))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: unit.ID.String()},
	}

	h.Update(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Equal(t, `{"error":"error"}`, string(body))
}

func TestUnitDelete_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	unit.FullName = "delete"

	req := httptest.NewRequest("DELETE", "http://example.com/api/v2/unit/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: unit.ID.String()},
	}

	h.Delete(c)

	resp := w.Result()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestUnitDelete_IDRequiredErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	req := httptest.NewRequest("DELETE", "http://example.com/api/v2/unit/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
	c.Request = req

	h.Delete(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, []byte(`{"error":"invalid unit ID"}`), body)
}

func TestUnitDelete_DeleteErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	unit.FullName = "error"

	req := httptest.NewRequest("DELETE", "http://example.com/api/v2/unit/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: unit.ID.String()},
	}

	h.Delete(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Equal(t, []byte(`{"error":"error"}`), body)
}

func TestUnitDelete_InUseConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	unit.FullName = "inuse"

	req := httptest.NewRequest("DELETE", "http://example.com/api/v2/unit/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: unit.ID.String()},
	}

	h.Delete(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.JSONEq(t, `{"error":"unit is used by 2 recipe(s)","recipe_count":2}`, string(body))
}

// batchFailID makes the mock's FindByIDs fail.
var batchFailID = uuid.New()

func (s *UnitServiceMock) FindByIDs(ids []uuid.UUID) ([]m.UnitDTO, error) {
	if ids[0] == batchFailID {
		return nil, errors.New("error")
	}
	return []m.UnitDTO{{ID: ids[0]}}, nil
}

func TestUnitGetAll_Batch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	id := uuid.New()

	tests := []struct {
		name       string
		ids        string
		wantStatus int
		wantBody   string
	}{
		{name: "returns the requested ones", ids: id.String(), wantStatus: http.StatusOK, wantBody: id.String()},
		{name: "rejects an invalid ID", ids: "nope", wantStatus: http.StatusBadRequest, wantBody: "ids contains an invalid ID"},
		{name: "reports a service failure", ids: batchFailID.String(), wantStatus: http.StatusInternalServerError, wantBody: "error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewUnitHandlers(&UnitServiceMock{}, nil)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/?ids="+tt.ids, nil)

			h.GetAll(c)

			assert.Equal(t, tt.wantStatus, w.Code)
			assert.Contains(t, w.Body.String(), tt.wantBody)
		})
	}
}

func TestUnitUpdate_Refused(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	for name, want := range map[string]int{"invalid": http.StatusBadRequest, "notfound": http.StatusNotFound, "duplicate": http.StatusConflict} {
		body, _ := json.Marshal(m.UnitDTO{FullName: name})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		oidc.SetPrincipal(c, &oidc.Principal{UserID: testUser.String()})
		c.Request = httptest.NewRequest(http.MethodPut, "/", bytes.NewReader(body))
		c.Params = gin.Params{{Key: "id", Value: uuid.NewString()}}

		h.Update(c)

		assert.Equal(t, want, w.Code, name)
	}
}

func TestUnitChanges_NoPrincipal(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUnitHandlers(&UnitServiceMock{}, &LoggerInterfaceMock{})

	for _, change := range []gin.HandlerFunc{h.Create, h.Update, h.Delete} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

		change(c)

		assert.Equal(t, http.StatusUnauthorized, w.Code)
	}
}
