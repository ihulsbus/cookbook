package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	services "metadata-service/internal/services/tag"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	"github.com/stretchr/testify/assert"
)

type TagServiceMock struct {
}

var (
	tags []models.TagDTO
	tag  models.TagDTO = models.TagDTO{
		ID:   uuid.New(),
		Name: "tag",
	}
)

func (s *TagServiceMock) FindAll(pagination models.PaginationRequest, withRecipeCounts bool) (models.PaginatedResponse[models.TagDTO], error) {
	if withRecipeCounts {
		count := int64(3)
		return models.PaginatedResponse[models.TagDTO]{Data: []models.TagDTO{{RecipeCount: &count}}}, nil
	}
	switch tag.Name {
	case "findall":
		return models.PaginatedResponse[models.TagDTO]{
			Data:       tags,
			Pagination: models.NewPaginationMetadata(pagination.Page, pagination.Limit, int64(len(tags))),
		}, nil
	default:
		return models.PaginatedResponse[models.TagDTO]{}, errors.New("error")
	}
}

func (s *TagServiceMock) FindSingle(tagDTO models.TagDTO) (models.TagDTO, error) {
	switch tag.Name {
	case "find":
		return tag, nil
	case "notfound":
		return models.TagDTO{}, errors.New("not found")
	default:
		return models.TagDTO{}, errors.New("error")
	}
}

func (s *TagServiceMock) Create(tagDTO models.TagDTO) (models.TagDTO, error) {
	switch tagDTO.Name {
	case "create":
		return tag, nil
	default:
		return models.TagDTO{}, errors.New("error")
	}
}

func (s *TagServiceMock) Update(tagDTO models.TagDTO) (models.TagDTO, error) {
	switch tagDTO.Name {
	case "update":
		return tag, nil
	default:
		return models.TagDTO{}, errors.New("error")
	}
}

func (s *TagServiceMock) Delete(tagDTO models.TagDTO) error {
	switch tag.Name {
	case "delete":
		return nil
	default:
		return errors.New("error")
	}
}

func TestTagGetAll_OK(t *testing.T) {
	tags = append(tags, tag)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	tag.Name = "findall"

	req := httptest.NewRequest("GET", "http://example.com/api/v2/tag", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.GetAll(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	pagination := models.NewPaginationMetadata(1, 25, int64(len(tags)))
	expectedResponse := models.PaginatedResponse[models.TagDTO]{Data: tags, Pagination: pagination}
	expectedBody, _ := json.Marshal(expectedResponse)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, expectedBody, body)
}

func TestTagGetAll_Error(t *testing.T) {
	tags = append(tags, tag)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	tag.Name = "error"

	req := httptest.NewRequest("GET", "http://example.com/api/v2/tag", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.GetAll(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Equal(t, `{"error":"error"}`, string(body))
}

func TestTagGet_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	req := httptest.NewRequest("GET", "http://example.com/api/v2/tag/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: tag.ID.String()},
	}

	tag.Name = "find"

	h.Get(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	expectedBody, _ := json.Marshal(tag)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, expectedBody, body)
}

func TestTagGet_IDErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	req := httptest.NewRequest("GET", "http://example.com/api/v2/tag/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	tag.Name = "find"

	h.Get(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, `{"error":"invalid tag ID"}`, string(body))
}

func TestTagGet_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	req := httptest.NewRequest("GET", "http://example.com/api/v2/tag/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: tag.ID.String()},
	}

	tag.Name = "notfound"

	h.Get(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assert.Equal(t, `{"error":"tag not found"}`, string(body))
}

func TestTagGet_FindErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	req := httptest.NewRequest("GET", "http://example.com/api/v2/tag/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: tag.ID.String()},
	}

	tag.Name = "finderr"

	h.Get(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Equal(t, `{"error":"error"}`, string(body))
}

func TestTagCreate_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	createTag := models.TagDTO{
		Name: "create",
	}
	reqBody, _ := json.Marshal(createTag)

	req := httptest.NewRequest("POST", "http://example.com/api/v2/tag/1", bytes.NewReader(reqBody))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.Create(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)
	assertBody, _ := json.Marshal(tag)

	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, assertBody, body)
}

func TestTagCreate_UnmarshalErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	req := httptest.NewRequest("POST", "http://example.com/api/v2/tag/1", bytes.NewReader([]byte{}))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.Create(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, `{"error":"expected a tag with a name of 1 to 100 characters"}`, string(body))
}

func TestTagCreate_CreateErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	createTag := models.TagDTO{
		Name: "createerr",
	}
	reqBody, _ := json.Marshal(createTag)

	req := httptest.NewRequest("POST", "http://example.com/api/v2/tag/1", bytes.NewReader(reqBody))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.Create(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Equal(t, `{"error":"error"}`, string(body))
}

func TestTagUpdate_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	tag.Name = "update"
	reqBody, _ := json.Marshal(tag)

	req := httptest.NewRequest("PUT", "http://example.com/api/v2/tag/1", bytes.NewReader(reqBody))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: tag.ID.String()},
	}

	h.Update(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, reqBody, body)
}

func TestTagUpdate_UnmarshalErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	req := httptest.NewRequest("PUT", "http://example.com/api/v2/tag/1", bytes.NewReader([]byte{}))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: tag.ID.String()},
	}

	h.Update(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, `{"error":"expected a tag with a name of 1 to 100 characters"}`, string(body))
}

func TestTagUpdate_IDRequiredErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	reqBody, _ := json.Marshal(tag)

	req := httptest.NewRequest("PUT", "http://example.com/api/v2/tag/1", bytes.NewReader(reqBody))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.Update(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, `{"error":"invalid tag ID"}`, string(body))
}

func TestTagUpdate_UpdateErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	tag.Name = "updatefail"
	reqBody, _ := json.Marshal(tag)

	req := httptest.NewRequest("PUT", "http://example.com/api/v2/tag/1", bytes.NewReader(reqBody))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: tag.ID.String()},
	}

	h.Update(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Equal(t, `{"error":"error"}`, string(body))
}

func TestTagDelete_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	tag.Name = "delete"

	req := httptest.NewRequest("DELETE", "http://example.com/api/v2/tag/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: tag.ID.String()},
	}

	h.Delete(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, []byte(``), body)
}

func TestTagDelete_IDRequiredErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	req := httptest.NewRequest("DELETE", "http://example.com/api/v2/tag/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req

	h.Delete(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, []byte(`{"error":"invalid tag ID"}`), body)
}

func TestTagDelete_DeleteErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	tag.Name = "deleteError"

	req := httptest.NewRequest("DELETE", "http://example.com/api/v2/tag/1", nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{
		gin.Param{Key: "id", Value: tag.ID.String()},
	}

	h.Delete(c)

	resp := w.Result()
	body, _ := io.ReadAll(resp.Body)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Equal(t, []byte(`{"error":"error"}`), body)
}

func TestTagGetAll_RecipeCountsAreForAdmins(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tag.Name = "findall"
	h := NewTagHandlers(&TagServiceMock{}, &models.LoggerInterfaceMock{})

	for role, want := range map[string]bool{"cookbook-admin": true, "cookbook-user": false} {
		t.Run(role, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			oidc.SetPrincipal(c, &oidc.Principal{Roles: []string{role}})

			h.GetAll(c)

			assert.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, want, strings.Contains(w.Body.String(), "recipe_count"))
		})
	}
}

// failingSave answers every create and update with err.
type failingSave struct {
	TagServiceMock
	err error
}

func (s *failingSave) Create(models.TagDTO) (models.TagDTO, error) { return models.TagDTO{}, s.err }
func (s *failingSave) Update(models.TagDTO) (models.TagDTO, error) { return models.TagDTO{}, s.err }

func TestTagSave_Refused(t *testing.T) {
	gin.SetMode(gin.TestMode)
	existing := models.TagDTO{ID: uuid.New(), Name: "Vegan"}

	tests := []struct {
		name       string
		tagName    string
		err        error
		wantStatus int
		wantBody   string
	}{
		{"taken", " vegan", &services.ConflictError{Existing: existing}, http.StatusConflict, `{"error":"tag already exists","tag":{"id":"` + existing.ID.String() + `","name":"Vegan"}}`},
		{"blank", " ", services.InvalidError("name is empty"), http.StatusBadRequest, `{"error":"name is empty"}`},
		{"too long", strings.Repeat("a", 101), nil, http.StatusBadRequest, `{"error":"expected a tag with a name of 1 to 100 characters"}`},
		{"unknown", "vegan", errors.New("not found"), http.StatusNotFound, `{"error":"tag not found"}`},
	}
	for _, tt := range tests {
		h := NewTagHandlers(&failingSave{err: tt.err}, &models.LoggerInterfaceMock{})
		for operation, handle := range map[string]gin.HandlerFunc{"create": h.Create, "update": h.Update} {
			t.Run(tt.name+" "+operation, func(t *testing.T) {
				body, _ := json.Marshal(models.TagDTO{Name: tt.tagName})
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
				c.Params = gin.Params{{Key: "id", Value: uuid.NewString()}}

				handle(c)

				assert.Equal(t, tt.wantStatus, w.Code)
				assert.JSONEq(t, tt.wantBody, w.Body.String())
			})
		}
	}
}
