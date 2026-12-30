package handlers

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	az "github.com/ihulsbus/cookbook/shared/authz"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
)

const (
	MaxImageSize = 5 << 20 // 5 MB

	entityTypeRecipe = "recipe"
)

// allowedEntityTypes lists what an image can belong to. Adding a type also
// takes an access rule in checkRecipeAccess and findByEntities, and a way to
// purge its images.
var allowedEntityTypes = []string{entityTypeRecipe}

type imageService interface {
	FindAll(pagination m.PaginationRequest) (m.PaginatedResponse[m.ImageDataDTO], error)
	FindByEntities(entityType string, entityIDs []uuid.UUID) ([]m.ImageDataDTO, error)
	Find(imageDTO m.ImageDataDTO) (m.ImageDataDTO, error)
	Create(imageDTO m.ImageFileDTO) (m.ImageDataDTO, error)
	Update(imageDTO m.ImageFileDTO) (m.ImageDataDTO, error)
	Delete(imageDTO m.ImageDataDTO) error
}

// recipeAuthorizer is a local interface so tests can fake *authz.Authorizer.
type recipeAuthorizer interface {
	CanRead(ctx context.Context, principal *oidc.Principal, recipeID uuid.UUID) (bool, error)
	CanWrite(ctx context.Context, principal *oidc.Principal, recipeID uuid.UUID) (bool, error)
	FilterReadable(ctx context.Context, principal *oidc.Principal, recipeIDs []uuid.UUID) ([]uuid.UUID, error)
}

type HttpHandler struct {
	imageService imageService
	authorizer   recipeAuthorizer
	logger       m.LoggerInterface
}

func NewHttpHandler(service imageService, authorizer recipeAuthorizer, logger m.LoggerInterface) *HttpHandler {
	return &HttpHandler{
		imageService: service,
		authorizer:   authorizer,
		logger:       logger,
	}
}

// principal extracts the authenticated caller set by oidc.Module.RequireAuth.
func (h HttpHandler) principal(ctx *gin.Context) (*oidc.Principal, bool) {
	principal, ok := oidc.PrincipalFromContext(ctx)
	if !ok {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated principal"})
		return nil, false
	}
	return principal, true
}

// checkRecipeAccess refuses every entity type other than "recipe": there is no
// rule for who may use those. On denial it writes a 404 itself, matching
// recipe-service's behavior of not revealing existence.
func (h HttpHandler) checkRecipeAccess(ctx *gin.Context, principal *oidc.Principal, entityType string, recipeID uuid.UUID, perm az.Permission) bool {
	if entityType != entityTypeRecipe {
		ctx.JSON(http.StatusNotFound, gin.H{"error": "no images found"})
		return false
	}

	var allowed bool
	var err error
	switch perm {
	case az.PermissionRead:
		allowed, err = h.authorizer.CanRead(ctx.Request.Context(), principal, recipeID)
	case az.PermissionWrite:
		allowed, err = h.authorizer.CanWrite(ctx.Request.Context(), principal, recipeID)
	}

	if err != nil {
		if errors.Is(err, az.ErrProjectionMiss) {
			ctx.JSON(http.StatusForbidden, gin.H{"error": "recipe access is not yet known - try again shortly"})
			return false
		}
		if errors.Is(err, az.ErrRecipeDeleted) {
			ctx.JSON(http.StatusNotFound, gin.H{"error": hh.RecipeNotFoundMessage})
			return false
		}
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "authorization check failed"})
		return false
	}

	if !allowed {
		ctx.JSON(http.StatusNotFound, gin.H{"error": "no images found"})
		return false
	}

	return true
}

// FindAll serves GET /images. With ?entityIDs=a,b,c&entityType=recipe (the
// default type) it returns the images of those entities to any caller,
// silently leaving out recipes they may not read. Without entityIDs it lists
// all images, which the router restricts to admins.
func (h HttpHandler) FindAll(ctx *gin.Context) {
	ids, isBatch, err := hh.ParseIDList(ctx, "entityIDs", hh.MaxBatchIDs)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if isBatch {
		entityType, ok := parseEntityType(ctx, ctx.DefaultQuery("entityType", entityTypeRecipe))
		if !ok {
			return
		}
		h.findByEntities(ctx, entityType, ids)
		return
	}

	pagination, err := hh.ParsePagination(ctx)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	imageDTO, err := h.imageService.FindAll(pagination)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, imageDTO)
}

func (h HttpHandler) findByEntities(ctx *gin.Context, entityType string, ids []uuid.UUID) {
	principal, ok := h.principal(ctx)
	if !ok {
		return
	}

	ids, err := h.authorizer.FilterReadable(ctx.Request.Context(), principal, ids)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "authorization check failed"})
		return
	}

	var images []m.ImageDataDTO
	if len(ids) > 0 {
		images, err = h.imageService.FindByEntities(entityType, ids)
		if err != nil {
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	ctx.JSON(http.StatusOK, m.SinglePage(images))
}

// parseEntityType returns raw as one of allowedEntityTypes, whatever its case.
// For any other type it writes a 400 and returns false.
func parseEntityType(ctx *gin.Context, raw string) (string, bool) {
	entityType := strings.ToLower(strings.TrimSpace(raw))
	if entityType == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "entityType is required"})
		return "", false
	}
	if !slices.Contains(allowedEntityTypes, entityType) {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "entityType must be one of: " + strings.Join(allowedEntityTypes, ", ")})
		return "", false
	}
	return entityType, true
}

func (h HttpHandler) Find(ctx *gin.Context) {
	principal, ok := h.principal(ctx)
	if !ok {
		return
	}

	var imageDTO m.ImageDataDTO
	var err error

	imageDTO.ID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid image ID"})
		return
	}

	imageDTO, err = h.imageService.Find(imageDTO)
	if err != nil {
		switch err.Error() {
		case "not found":
			ctx.JSON(http.StatusNotFound, gin.H{"error": "no images found"})
			return
		default:
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	// :id is an IMAGE id, so it must be resolved first to learn which recipe it belongs to.
	if !h.checkRecipeAccess(ctx, principal, imageDTO.EntityType, imageDTO.EntityID, az.PermissionRead) {
		return
	}

	ctx.JSON(http.StatusOK, imageDTO)
}

func (h HttpHandler) SearchByRecipe(ctx *gin.Context) {
	principal, ok := h.principal(ctx)
	if !ok {
		return
	}

	var imageDTO m.ImageDataDTO
	var err error

	imageDTO.EntityType, ok = parseEntityType(ctx, ctx.Query("entityType"))
	if !ok {
		return
	}
	imageDTO.EntityID, err = uuid.Parse(ctx.Query("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid image ID"})
		return
	}

	// entityType/entityID are already known from the query here, so the
	// access check can run before touching the database at all.
	if !h.checkRecipeAccess(ctx, principal, imageDTO.EntityType, imageDTO.EntityID, az.PermissionRead) {
		return
	}

	imageDTO, err = h.imageService.Find(imageDTO)
	if err != nil {
		switch err.Error() {
		case "not found":
			ctx.JSON(http.StatusNotFound, gin.H{"error": "no images found"})
			return
		default:
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	ctx.JSON(http.StatusOK, imageDTO)
}

func (h HttpHandler) Create(ctx *gin.Context) {
	principal, ok := h.principal(ctx)
	if !ok {
		return
	}

	var file multipart.File
	var imageFileDTO m.ImageFileDTO
	var err error

	imageFileDTO.EntityID, err = uuid.Parse(ctx.Param("entityID"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid entityID"})
		return
	}

	imageFileDTO.EntityType, ok = parseEntityType(ctx, ctx.Param("entityType"))
	if !ok {
		return
	}

	// entityType/entityID come straight from the path, so write access
	// can be checked before accepting the upload at all.
	if !h.checkRecipeAccess(ctx, principal, imageFileDTO.EntityType, imageFileDTO.EntityID, az.PermissionWrite) {
		return
	}

	var header *multipart.FileHeader
	file, header, err = ctx.Request.FormFile("image")
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "image file is required"})
		return
	}
	defer file.Close()

	image := io.TeeReader(file, &imageFileDTO.File)

	err = h.verifyImage(&imageFileDTO, image, header)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	imageDataDTO, err := h.imageService.Create(imageFileDTO)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusCreated, imageDataDTO)

}

func (h HttpHandler) Update(ctx *gin.Context) {
	principal, ok := h.principal(ctx)
	if !ok {
		return
	}

	var file multipart.File
	var imageFileDTO m.ImageFileDTO
	var err error

	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid image ID"})
		return
	}

	// Set from the path param, not the body, so a body ID can't override it.
	imageFileDTO.ID = id

	// :id is an IMAGE id, so it must be resolved first to learn which recipe it belongs to.
	existing, err := h.imageService.Find(m.ImageDataDTO{ID: id})
	if err != nil {
		ctx.JSON(http.StatusNotFound, gin.H{"error": "no images found"})
		return
	}
	if !h.checkRecipeAccess(ctx, principal, existing.EntityType, existing.EntityID, az.PermissionWrite) {
		return
	}
	imageFileDTO.EntityID = existing.EntityID
	imageFileDTO.EntityType = existing.EntityType

	var header *multipart.FileHeader
	file, header, err = ctx.Request.FormFile("image")
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	defer file.Close()

	image := io.TeeReader(file, &imageFileDTO.File)

	err = h.verifyImage(&imageFileDTO, image, header)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	imageDataDTO, err := h.imageService.Update(imageFileDTO)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, imageDataDTO)
}

func (h HttpHandler) Delete(ctx *gin.Context) {
	principal, ok := h.principal(ctx)
	if !ok {
		return
	}

	var imageDTO m.ImageDataDTO
	var err error

	imageDTO.ID, err = uuid.Parse(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid image ID"})
		return
	}

	// :id is an IMAGE id, so it must be resolved first to learn which recipe it belongs to.
	existing, err := h.imageService.Find(imageDTO)
	if err != nil {
		ctx.JSON(http.StatusNotFound, gin.H{"error": "no images found"})
		return
	}
	if !h.checkRecipeAccess(ctx, principal, existing.EntityType, existing.EntityID, az.PermissionWrite) {
		return
	}

	err = h.imageService.Delete(imageDTO)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	ctx.Status(http.StatusNoContent)
}

func (h HttpHandler) verifyImage(imageFileDTO *m.ImageFileDTO, file io.Reader, header *multipart.FileHeader) error {
	var err error

	imageFileDTO.Size = header.Size
	if imageFileDTO.Size > MaxImageSize {

		return errors.New("image file is too large")
	}

	var img image.Image
	imageFileDTO.Type = header.Header.Get("Content-Type")
	switch imageFileDTO.Type {
	case "image/jpeg":
		img, err = jpeg.Decode(file)
	case "image/png":
		img, err = png.Decode(file)
	default:
		return fmt.Errorf("unsupported image format: %s", imageFileDTO.Type)
	}
	if err != nil {
		return fmt.Errorf("invalid image: %v", err)
	}

	width := img.Bounds().Dx()
	height := img.Bounds().Dy()
	if width < 300 || height < 300 {
		return errors.New("image dimensions are too small. Dimensions need to be between 300x300 and 1000x1000")
	}

	if width > 1000 || height > 1000 {
		return errors.New("image dimensions are too big. Dimensions need to be between 300x300 and 1000x1000")
	}

	return nil
}
